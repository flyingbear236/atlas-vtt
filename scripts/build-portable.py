#!/usr/bin/env python3
import argparse
import base64
import gzip
import hashlib
import http.client
import io
import os
import posixpath
import re
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.error
import urllib.request
import zlib
from collections import defaultdict
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path, PurePosixPath


ROOT = Path(__file__).resolve().parents[1]
OUTPUT = ROOT / '.tmp' / 'atlas-build'
ALPINE_HOSTS = ('dl-cdn.alpinelinux.org', 'dl-3.alpinelinux.org', 'dl-4.alpinelinux.org')
ALPINE = f'https://{ALPINE_HOSTS[0]}/alpine/v3.23'
ARCHITECTURES = {'x86_64': ('amd64', 'x86_64'), 'arm64': ('arm64', 'aarch64')}
# The HEIF module decodes AVIF. The ImageMagick module supplies BMP support.
RUNTIME_PACKAGES = ('vips-tools', 'vips-heif', 'vips-magick', 'imagemagick')
RUNTIME_PATHS = ('lib', 'usr/lib', 'etc/ImageMagick-7', 'etc/fonts', 'usr/share')
VIPS_TOOLS = ('vips', 'vipsheader')

START_SCRIPT = '''#!/bin/sh
set -eu
root=$(CDPATH= cd -P -- "$(dirname -- "$0")" && pwd)
export ATLAS_VIPS="$root/bin/vips"
exec "$root/bin/atlas" -addr 127.0.0.1:8080 -data "$root/data" "$@"
'''

VIPS_SCRIPT = '''#!/bin/sh
set -eu
runtime=$(CDPATH= cd -P -- "$(dirname -- "$0")/../runtime" && pwd)
export VIPSHOME="$runtime/usr"
export MAGICK_CONFIGURE_PATH="$runtime/etc/ImageMagick-7"
export MAGICK_CODER_MODULE_PATH="$runtime/{coders}"
export FONTCONFIG_PATH="$runtime/etc/fonts"
unset LD_PRELOAD LD_LIBRARY_PATH
exec "$runtime/lib/ld-musl-{architecture}.so.1" \\
    --library-path "$runtime/lib:$runtime/usr/lib" \\
    "$runtime/usr/bin/{tool}" "$@"
'''

RELEASE_README = '''Atlas для Linux

Запустите sh start.sh из этой папки и откройте http://127.0.0.1:8080.
Нажмите Ctrl+C для остановки сервера.

Сервер, веб-интерфейс, кубики и libvips уже входят в архив.
Сохранения лежат в папке data. При переносе существующих столов скопируйте
туда содержимое папки data из предыдущей установки до запуска сервера.

Для доступа из локальной сети запустите sh start.sh -addr 0.0.0.0:8080
и откройте http://IP-адрес-сервера:8080 с другого компьютера.
'''


def download(url, expected_size=None):
    # A reset mid-response must not discard the entire build. Only change
    # the mirror, keeping the release, architecture and exact package path.
    for attempt, host in enumerate(ALPINE_HOSTS, start=1):
        source = url.replace(ALPINE_HOSTS[0], host, 1)
        try:
            with urllib.request.urlopen(source, timeout=45) as response:
                data = response.read()
            if expected_size is not None and len(data) != expected_size:
                raise OSError(f'Expected {expected_size} bytes, got {len(data)}')
            return data
        except (OSError, http.client.IncompleteRead) as error:
            if isinstance(error, urllib.error.HTTPError):
                error.close()
                if error.code < 500 and error.code not in (404, 408, 429):
                    raise OSError(f'{source}: {error}') from error
            if attempt == len(ALPINE_HOSTS):
                raise OSError(f'{source} failed after {attempt} attempts: {error}') from error
            print(f'{source}: {error}. Retrying via {ALPINE_HOSTS[attempt]}', file=sys.stderr, flush=True)
            time.sleep(attempt)


def resolve_packages(architecture):
    packages = {}
    providers = defaultdict(list)
    for repository in ('main', 'community'):
        base_url = f'{ALPINE}/{repository}/{architecture}'
        with tarfile.open(fileobj=io.BytesIO(download(f'{base_url}/APKINDEX.tar.gz'))) as index:
            records = index.extractfile('APKINDEX').read().decode().split('\n\n')
        for record in filter(str.strip, records):
            fields = dict(line.split(':', 1) for line in record.strip().splitlines())
            name, version = fields['P'], fields['V']
            if name in packages:
                continue
            fields['url'] = f'{base_url}/{name}-{version}.apk'
            packages[name] = fields
            for capability in fields.get('p', '').split():
                provided_name, _, provided_version = capability.partition('=')
                providers[provided_name].append((name, provided_version))

    selected = {}

    def visit(requirement):
        if requirement == '/bin/sh':
            return  # Launchers and APK tools use the Linux host's shell.
        name, operator, version = re.fullmatch(r'([^<>=~]+)([<>=~]*)(.*)', requirement).groups()
        candidates = [(name, packages[name]['V'])] if name in packages else providers[name]
        if operator == '=':
            candidates = [candidate for candidate in candidates if candidate[1] == version]
        elif operator or name.startswith('!'):
            raise ValueError(f'Unsupported Alpine dependency constraint {requirement!r}')
        if len(candidates) != 1:
            raise ValueError(f'Expected one Alpine provider for {requirement!r}, found {candidates}')
        package_name, _ = candidates[0]
        if package_name not in selected:
            package = selected[package_name] = packages[package_name]
            for dependency in package.get('D', '').split():
                visit(dependency)

    for name in RUNTIME_PACKAGES:
        visit(name)
    return [selected[name] for name in sorted(selected)]


def unpack_gzip_member(blob):
    decoder = zlib.decompressobj(wbits=31)
    data = decoder.decompress(blob)
    if not decoder.eof:
        raise ValueError('Incomplete Alpine APK gzip member')
    return data, decoder.unused_data


def download_apk(package):
    return download(package['url'], int(package['S']))


def open_verified_apk(package, blob):
    # APK v2 stores signature, control and payload in separate gzip members.
    _, rest = unpack_gzip_member(blob)
    control, payload = unpack_gzip_member(rest)
    control_checksum = hashlib.sha1(rest[:len(rest) - len(payload)]).digest()
    if package['C'] != 'Q1' + base64.b64encode(control_checksum).decode():
        raise ValueError(f"APK control checksum mismatch for {package['P']}")
    with tarfile.open(fileobj=io.BytesIO(control), mode='r:') as metadata:
        info = metadata.extractfile('.PKGINFO').read().decode().splitlines()
    if f'datahash = {hashlib.sha256(payload).hexdigest()}' not in info:
        raise ValueError(f"APK payload checksum mismatch for {package['P']}")
    return tarfile.open(fileobj=io.BytesIO(gzip.decompress(payload)), mode='r:')


def add_entry(archive, name, payload=None, mode=0o644):
    item = tarfile.TarInfo(name)
    item.mode = mode
    if payload is None:
        item.type = tarfile.DIRTYPE
        archive.addfile(item)
    else:
        item.size = len(payload)
        archive.addfile(item, io.BytesIO(payload))


def copy_runtime(archive, packages):
    paths = {}
    tool_paths = {f'usr/bin/{tool}' for tool in VIPS_TOOLS}
    with ThreadPoolExecutor(max_workers=8) as pool:
        for package, blob in zip(packages, pool.map(download_apk, packages)):
            with open_verified_apk(package, blob) as source:
                for item in source:
                    path = PurePosixPath(item.name)
                    if path.is_absolute() or '..' in path.parts:
                        raise ValueError(f'Unsafe APK path {item.name!r}')
                    name = path.as_posix()
                    if name not in tool_paths and not any(path.is_relative_to(root) for root in RUNTIME_PATHS):
                        continue
                    if name in paths:
                        if item.isdir() and paths[name] == tarfile.DIRTYPE:
                            continue
                        raise ValueError(f'Conflicting APK file {name!r}')
                    paths[name] = item.type
                    item.name = f'atlas/runtime/{name}'
                    item.pax_headers.clear()
                    item.uid = item.gid = 0
                    item.uname = item.gname = ''
                    if item.issym():
                        directory = posixpath.dirname(name)
                        if item.linkname.startswith('/'):
                            item.linkname = posixpath.relpath(item.linkname.lstrip('/'), directory)
                        target = posixpath.normpath(posixpath.join(directory, item.linkname))
                        if target == '..' or target.startswith('../'):
                            raise ValueError(f'Unsafe APK symlink {name!r}')
                    elif item.islnk():
                        target = PurePosixPath(item.linkname.lstrip('/'))
                        if not target.parts or '..' in target.parts:
                            raise ValueError(f'Unsafe APK hard link {name!r}')
                        item.linkname = f'atlas/runtime/{target}'
                    elif not (item.isfile() or item.isdir()):
                        raise ValueError(f'Unsupported APK entry {name!r}')
                    archive.addfile(item, source.extractfile(item) if item.isfile() else None)
    return paths


def package_atlas(destination, binary, architecture, packages):
    with tarfile.open(destination, mode='w:gz', compresslevel=6) as archive:
        for directory in ('atlas', 'atlas/bin', 'atlas/data', 'atlas/runtime'):
            add_entry(archive, directory, mode=0o755)
        add_entry(archive, 'atlas/start.sh', START_SCRIPT.encode(), mode=0o755)
        add_entry(archive, 'atlas/README.txt', RELEASE_README.encode())
        contents = archive.gettarinfo(binary, 'atlas/bin/atlas')
        contents.mode = 0o755
        contents.uid = contents.gid = 0
        contents.uname = contents.gname = ''
        with binary.open('rb') as executable:
            archive.addfile(contents, executable)

        paths = copy_runtime(archive, packages)
        required = {f'lib/ld-musl-{architecture}.so.1', 'usr/bin/vips', 'usr/bin/vipsheader'}
        if missing := required - paths.keys():
            raise ValueError(f'Incomplete libvips runtime, missing {sorted(missing)}')
        coders = [posixpath.dirname(name) for name in paths if re.fullmatch(r'usr/lib/ImageMagick-[^/]+/[^/]+/coders/bmp\.so', name)]
        plugins = {PurePosixPath(name).name for name in paths if name.startswith('usr/lib/vips-modules-')}
        if len(coders) != 1 or not {'vips-heif.so', 'vips-magick.so'} <= plugins:
            raise ValueError('The libvips AVIF or BMP plugin is missing')
        for tool in VIPS_TOOLS:
            launcher = VIPS_SCRIPT.format(architecture=architecture, tool=tool, coders=coders[0])
            add_entry(archive, f'atlas/bin/{tool}', launcher.encode(), mode=0o755)

        table = ['Package\tVersion\tLicense\tAlpine APK']
        table.extend('\t'.join(package.get(key, '') for key in ('P', 'V', 'L', 'url')) for package in packages)
        add_entry(archive, 'atlas/runtime/alpine-packages.tsv', ('\n'.join(table) + '\n').encode())


def build(target):
    go_arch, alpine_arch = ARCHITECTURES[target]
    destination = OUTPUT / f'atlas-portable-linux-{target}.tar.gz'
    with tempfile.TemporaryDirectory(prefix='build-', dir=OUTPUT) as staging:
        binary = Path(staging) / 'atlas'
        environment = dict(os.environ, CGO_ENABLED='0', GOOS='linux', GOARCH=go_arch, GOAMD64='v1', GOARM64='v8.0')
        print(f'Building Atlas for Linux {target}', flush=True)
        subprocess.run(
            ['go', 'build', '-trimpath', '-mod=readonly', '-ldflags', '-s -w', '-o', str(binary), '.'],
            cwd=ROOT, env=environment, check=True,
        )
        print(f'Resolving Alpine packages for {alpine_arch}', flush=True)
        packages = resolve_packages(alpine_arch)
        print(f'Packaging libvips and its dependencies ({len(packages)} Alpine packages)', flush=True)
        # Create the archive beside its final path to inherit the output directory's Windows ACL.
        with tempfile.NamedTemporaryFile(prefix=destination.name, suffix='.tmp', dir=OUTPUT, delete=False) as temporary:
            ready = Path(temporary.name)
        try:
            package_atlas(ready, binary, alpine_arch, packages)
            ready.replace(destination)
        finally:
            ready.unlink(missing_ok=True)
    print(destination)


def main():
    parser = argparse.ArgumentParser(description='Build a standalone Linux Atlas release with libvips.')
    parser.add_argument('--arch', choices=(*ARCHITECTURES, 'all'), default='x86_64', help='target architecture (default: x86_64)')
    args = parser.parse_args()
    OUTPUT.mkdir(parents=True, exist_ok=True)
    for target in ARCHITECTURES if args.arch == 'all' else (args.arch,):
        build(target)


if __name__ == '__main__':
    try:
        main()
    except (OSError, ValueError, tarfile.TarError, subprocess.CalledProcessError) as error:
        sys.exit(f'Atlas build failed: {error}')
