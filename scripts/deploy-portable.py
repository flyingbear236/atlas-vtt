#!/usr/bin/env python3
import argparse
import hashlib
import shlex
import struct
import subprocess
import sys
import tarfile
import tempfile
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]
DEFAULT_ARCHIVE = ROOT / '.tmp' / 'atlas-build' / 'atlas-portable-linux-x86_64.tar.gz'
BINARY_MEMBER = 'atlas/bin/atlas'
ELF_MACHINES = {62: 'x86_64', 183: 'aarch64'}

# These are the paths and the HTTP address used by the existing Atlas service.
DEPLOY = r'''
set -eu
umask 077
expected=$1
architecture=$2
service=atlas.service
binary=/opt/atlas/bin/atlas
data=/var/lib/atlas
gate="$data/.atlas-deploy-pending"
url=http://127.0.0.1:8080/
backup_root=/var/backups/atlas

fail() {
    printf '%s\n' "$*" >&2
    exit 1
}

check_binary() {
    printf '%s  %s\n' "${2:-$expected}" "$1" | sha256sum --check --status -
}

wait_for_atlas() (
    attempt=0
    while [ "$attempt" -lt 180 ]; do
        attempt=$((attempt + 1))
        if http_status=$(curl -fsS --max-time 2 -o /dev/null -w '%{http_code}' "$url${2:-}" 2>/dev/null) &&
           [ "$http_status" = "${3:-200}" ] && systemctl is-active --quiet "$service"; then
            running_pid=$(systemctl show "$service" -p MainPID --value)
            if check_binary "/proc/$running_pid/exe" "$1"; then
                return 0
            fi
        fi
        sleep 1
    done
    return 1
)

prune_backups() (
    export LC_ALL=C
    set --
    for candidate in "$backup_root"/*; do
        [ "$candidate" != "$backup" ] && [ -d "$candidate" ] && [ ! -L "$candidate" ] || continue
        [ -f "$candidate/atlas" ] && [ -s "$candidate/atlas" ] && [ -d "$candidate/data" ] || continue
        if printf '%s\0' "${candidate##*/}" | grep -zExq '[0-9]{8}T[0-9]{6}Z(-[a-f0-9]{7,40})?\.[a-zA-Z0-9]{6}'; then
            set -- "$@" "$candidate"
        fi
    done

    # Keep the backup just created and the two newest previous backups.
    while [ "$#" -gt 2 ]; do
        rm -rf --one-file-system --preserve-root=all -- "$1" || return 1
        printf 'Удалена старая резервная копия: %s\n' "$1"
        shift
    done
)

prune_backups_or_warn() {
    if ! prune_backups; then
        printf '%s\n' 'Не удалось очистить старые резервные копии.' >&2
    fi
}

[ "$(id -u)" -eq 0 ] || fail 'Для выкладки нужен вход по SSH от root.'
[ "$(uname -m)" = "$architecture" ] || fail 'Архитектура архива не совпадает с сервером.'
exec 9>/run/lock/atlas-deploy.lock
flock -n 9 || fail 'На сервере уже выполняется выкладка Atlas.'
systemctl is-active --quiet "$service" || fail 'Сервис atlas.service не запущен.'
pid=$(systemctl show "$service" -p MainPID --value)
[ "$(readlink "/proc/$pid/exe")" = "$binary" ] || fail 'Сервис запущен из другого бинарника.'
active_data=$(tr '\000' '\n' < "/proc/$pid/cmdline" | awk '
    /^--?data=/ { sub(/^--?data=/, ""); path=$0 }
    /^--?data$/ { getline; path=$0 }
    END { print path }
')
[ "$active_data" = "$data" ] && [ -d "$data" ] && [ ! -L "$data" ] ||
    fail 'Сервис использует другой каталог данных.'
[ ! -e "$gate" ] || fail 'Обнаружена незавершённая выкладка Atlas.'

stage=$(mktemp "$(dirname "$binary")/.atlas-deploy.XXXXXX")
pending_backup=
stopping=0
replaced=0
finish() {
    status=$?
    trap - EXIT
    trap '' HUP INT TERM
    set +e
    if [ "$status" -ne 0 ] && [ "$stopping" -eq 1 ]; then
        if [ "$replaced" -eq 1 ]; then
            [ -f "$gate" ] || { printf '%s\n' 'Доступ уже открыт, автоматический откат запрещён.' >&2; exit "$status"; }
            printf '%s\n' 'Возвращаю прежний бинарник Atlas и его данные.' >&2
            if ! { systemctl stop "$service" &&
                   restore=$(mktemp -d /var/lib/.atlas-restore.XXXXXX) &&
                   cp -a --reflink=auto "$backup/data" "$restore/data" &&
                   cp -a "$backup/atlas" "$stage" &&
                   mv -T "$data" "$restore/failed" &&
                   mv -T "$restore/data" "$data" &&
                   mv -T "$stage" "$binary"; }; then
                printf 'Откат не удался. Резервная копия: %s\n' "$backup" >&2
                exit "$status"
            fi
            rm -rf --one-file-system --preserve-root=all -- "$restore"
        elif [ -f "$gate" ]; then
            rm -f -- "$gate"
        fi
        if ! systemctl start "$service"; then
            printf 'Прежний Atlas не запустился. Резервная копия: %s\n' "$backup" >&2
        elif [ -d "$backup/data" ]; then
            if previous=$(sha256sum "$backup/atlas") && wait_for_atlas "${previous%% *}"; then
                printf '%s\n' 'Прежний Atlas восстановлен, HTTP 200.'
                prune_backups_or_warn
            else
                printf 'Прежний Atlas не прошёл проверку запуска. Резервная копия: %s\n' "$backup" >&2
            fi
        fi
    fi
    rm -f -- "$stage"
    if [ -n "$pending_backup" ]; then
        rm -rf --one-file-system --preserve-root=all -- "$pending_backup"
    fi
    exit "$status"
}
trap finish EXIT
trap 'exit 1' HUP INT TERM

cat > "$stage"
check_binary "$stage" || fail 'Контрольная сумма загруженного бинарника не совпала.'
if check_binary "$binary"; then
    printf '%s\n' 'Этот бинарник уже установлен.'
    exit 0
fi

[ ! -L "$backup_root" ] || fail 'Каталог резервных копий является символической ссылкой.'
install -d -m 0700 "$backup_root"
pending_backup=$(mktemp -d "$backup_root/.pending-$(date -u +%Y%m%dT%H%M%SZ).XXXXXX")
backup="$backup_root/${pending_backup##*/.pending-}"
cp -a "$binary" "$pending_backup/atlas"
chown --reference="$binary" "$stage"
chmod --reference="$binary" "$stage"

stopping=1
systemctl stop "$service"
cp -a --reflink=auto "$data" "$pending_backup/data"
mv -T -- "$pending_backup" "$backup"
pending_backup=
printf 'Резервная копия: %s\n' "$backup"
: > "$gate"
replaced=1
mv -T "$stage" "$binary"
systemctl start "$service"

wait_for_atlas "$expected" _atlas/ready 204 || fail 'Atlas не прошёл проверку запуска.'
rm -- "$gate"
stopping=0
wait_for_atlas "$expected" || fail 'После открытия доступа Atlas не ответил на HTTP-запрос.'
printf '%s\n' 'Atlas обновлён, HTTP 200.'
prune_backups_or_warn
'''


def extract_binary(archive_path, destination):
    with tarfile.open(archive_path, mode='r|gz') as archive:
        for member in archive:
            if member.name != BINARY_MEMBER:
                continue
            if not member.isfile():
                raise ValueError(f'{BINARY_MEMBER} должен быть обычным файлом')
            with archive.extractfile(member) as source:
                header = source.read(64)
                if len(header) != 64 or not header.startswith(b'\x7fELF\x02\x01\x01'):
                    raise ValueError(f'{BINARY_MEMBER} не является 64-битным ELF')
                architecture = ELF_MACHINES.get(struct.unpack_from('<H', header, 18)[0])
                if architecture is None:
                    raise ValueError('Неподдерживаемая архитектура бинарника')
                checksum = hashlib.sha256(header)
                destination.write(header)
                for chunk in iter(lambda: source.read(1024 * 1024), b''):
                    checksum.update(chunk)
                    destination.write(chunk)
                destination.seek(0)
                return architecture, checksum.hexdigest()
    raise ValueError(f'В архиве отсутствует {BINARY_MEMBER}')


def main():
    parser = argparse.ArgumentParser(description='Выложить готовый portable-архив Atlas по SSH.')
    parser.add_argument('server', help='SSH-адрес, например root@server')
    parser.add_argument('--archive', type=Path, default=DEFAULT_ARCHIVE, help='путь к готовому .tar.gz')
    parser.add_argument('--identity', type=Path, help='путь к приватному SSH-ключу')
    parser.add_argument('--port', type=int, help='порт SSH')
    args = parser.parse_args()

    ssh = [
        'ssh', '-T',
        '-o', 'ConnectTimeout=10',
        '-o', 'ServerAliveInterval=15',
        '-o', 'ServerAliveCountMax=3',
    ]
    if args.identity:
        ssh.extend(['-o', 'IdentitiesOnly=yes', '-i', str(args.identity.expanduser())])
    if args.port is not None:
        ssh.extend(['-p', str(args.port)])

    archive_path = args.archive.expanduser().resolve()
    with tempfile.TemporaryFile() as binary:
        architecture, checksum = extract_binary(archive_path, binary)
        print(f'{archive_path} → {args.server} ({architecture})', flush=True)
        remote_command = shlex.join(['sh', '-c', DEPLOY, 'atlas-deploy', checksum, architecture])
        subprocess.run([*ssh, '--', args.server, remote_command], stdin=binary, check=True)


if __name__ == '__main__':
    try:
        main()
    except subprocess.CalledProcessError as error:
        sys.exit(f'Выкладка Atlas завершилась ошибкой (код {error.returncode}).')
    except (OSError, ValueError, tarfile.TarError) as error:
        sys.exit(f'Выкладка Atlas завершилась ошибкой: {error}')
