"""Copy one committed Atlas snapshot with immutable assets and saved fog."""

import argparse
from contextlib import closing
import json
from pathlib import Path
import re
import shutil
import sqlite3
import tempfile
import time


def fog_versions(root):
    versions = {}
    for path in (root / "fog").glob("*.fog"):
        if path.is_symlink() or not path.is_file():
            raise ValueError(f"Unexpected fog file {path}")
        info = path.stat()
        versions[path.name] = (info.st_ino, info.st_size, info.st_mtime_ns)
    return versions


def backup(root, target):
    root, target = root.resolve(strict=True), target.absolute()
    if target.exists() or target.is_symlink() or root in target.resolve().parents:
        raise ValueError("Choose a new backup directory outside the data directory")
    if not (root / "atlas.db.active").is_file() or (root / ".atlas-deploy-pending").exists():
        raise ValueError("Database is not active or an upgrade is in progress")
    stage = Path(tempfile.mkdtemp(dir=target.parent, prefix=".atlas-copy-"))
    try:
        # Fog files are replaced atomically. Check that the copies still match
        # at the instant we pin a read transaction, before copying any assets.
        versions = fog_versions(root)
        (stage / "fog").mkdir()
        for name in versions:
            shutil.copyfile(root / "fog" / name, stage / "fog" / name)
        uri = (root / "atlas.db").as_uri() + "?mode=ro"
        with closing(sqlite3.connect(stage / "atlas.db")) as dest:
            with closing(sqlite3.connect(uri, uri=True, timeout=3)) as src:
                src.execute("BEGIN")
                if src.execute("SELECT ready,data_version FROM storage").fetchone() != (1, 1):
                    raise ValueError("Unsupported database format")
                if src.execute("PRAGMA user_version").fetchone() != (1,):
                    raise ValueError("Unsupported schema")
                if versions != fog_versions(root):
                    raise RuntimeError("Fog changed during snapshot, retry backup")
                deadline = time.monotonic() + 60

                def limit_read(status, remaining, total):
                    if time.monotonic() > deadline:
                        raise TimeoutError("Backup exceeded WAL read deadline")

                src.backup(dest, pages=256, progress=limit_read)
            if dest.execute("PRAGMA integrity_check").fetchone() != ("ok",):
                raise ValueError("Backup integrity check failed")
            if dest.execute("PRAGMA foreign_key_check").fetchone():
                raise ValueError("Backup contains invalid references")
            (stage / "assets").mkdir()
            for asset, body in dest.execute("SELECT id,body FROM objects WHERE kind='asset' GROUP BY id"):
                if not re.fullmatch("[a-f0-9]{64}", asset):
                    raise ValueError("Invalid asset ID")
                source = root / "assets" / asset
                required = "avatar.png" if json.loads(body).get("kind") == "avatar" else "original"
                if source.is_symlink() or not (source / required).is_file():
                    raise ValueError(f"Missing {required} for {asset}")
                # Never dereference symbolic links to files outside the catalog.
                copied = shutil.copytree(
                    source, stage / "assets" / asset, symlinks=True,
                    ignore=shutil.ignore_patterns(".representation-*", ".media-preview-*"),
                )
                if any(path.is_symlink() for path in copied.rglob("*")):
                    raise ValueError(f"Unexpected symbolic link for {asset}")
            live = set()
            for (body,) in dest.execute("SELECT body FROM objects WHERE kind='1.scene'"):
                grid = json.loads(body).get("fog")
                if grid:
                    live.add(grid["id"] + ".fog")
            for name in versions.keys() - live:
                (stage / "fog" / name).unlink()
        (stage / "atlas.db.active").write_bytes(b"atlas.db\n")
        if target.exists():
            raise FileExistsError(target)
        stage.rename(target)
    finally:
        if stage.exists():
            shutil.rmtree(stage)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("data", type=Path)
    parser.add_argument("destination", type=Path)
    args = parser.parse_args()
    backup(args.data, args.destination)
