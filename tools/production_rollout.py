#!/usr/bin/env python3
"""Run a staged RF4 production rollout and retain its validated rollback."""

import argparse
import contextlib
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import sqlite3
import subprocess
import sys
import tempfile
from urllib.request import urlopen
import uuid


ROOT = Path('/opt/rf4server')
STAGE = re.compile(r'\.release-stage\.[A-Za-z0-9]{8}')
GENERATION = re.compile(r'rollback-[a-f0-9]{32}')
BACKUP_FILES = (
    'bin/gameserver',
    'bin/gateway',
    'bin/admin',
    'config.yaml',
    'server_data/static.sqlite3',
)
OPTIONAL_BACKUP_FILES = ('server_data/compat_parts.json',)
PLAYER_DB = 'data/rf4server.db'


def digest(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def regular_file(path):
    if not path.is_file() or path.resolve(strict=True) != path:
        raise ValueError(f'Expected a regular file at {path}')
    return path


def private_dir(path):
    if (not path.is_dir() or path.resolve(strict=True) != path
            or path.stat().st_uid != os.geteuid() or path.stat().st_mode & 0o077):
        raise ValueError(f'Expected a private deployment directory at {path}')


def validated_stage(base, stage):
    if stage.parent != base or not STAGE.fullmatch(stage.name):
        raise ValueError(f'Unexpected release stage {stage}')
    private_dir(stage)
    return regular_file(stage / 'rollout.py')


def store_directory(base):
    store = base / '.production-rollbacks'
    store.mkdir(mode=0o700, exist_ok=True)
    private_dir(store)
    return store


def new_generation(store):
    path = store / f'rollback-{uuid.uuid4().hex}'
    path.mkdir(mode=0o700)
    return path


def sqlite_check(path):
    uri = regular_file(path).as_uri() + '?mode=ro&immutable=1'
    with contextlib.closing(sqlite3.connect(uri, uri=True)) as db:
        if db.execute('PRAGMA integrity_check').fetchall() != [('ok',)]:
            raise RuntimeError(f'Rollback database failed integrity check: {path}')


def snapshot(base, generation):
    hashes = {}
    names = BACKUP_FILES + tuple(name for name in OPTIONAL_BACKUP_FILES if (base / name).exists())
    for name in names:
        source = regular_file(base / name)
        target = generation / name
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(source, target)
        hashes[name] = digest(source)
        if digest(target) != hashes[name]:
            raise RuntimeError(f'Rollback copy changed: {name}')

    source_db = regular_file(base / PLAYER_DB)
    target_db = generation / PLAYER_DB
    target_db.parent.mkdir()
    with contextlib.closing(sqlite3.connect(source_db.as_uri() + '?mode=ro', uri=True, timeout=8)) as source:
        with contextlib.closing(sqlite3.connect(target_db)) as target:
            source.backup(target)
    sqlite_check(target_db)
    hashes[PLAYER_DB] = digest(target_db)
    return hashes


def verify_snapshot(generation, hashes):
    for name, expected in hashes.items():
        if digest(regular_file(generation / name)) != expected:
            raise RuntimeError(f'Validated rollback copy changed: {name}')


def write_pointer(path, value):
    with tempfile.NamedTemporaryFile(dir=path.parent, mode='w', encoding='ascii', delete=False) as pointer:
        pending = Path(pointer.name)
        pointer.write(value + '\n')
        pointer.flush()
        os.fsync(pointer.fileno())
    try:
        os.replace(pending, path)
    finally:
        pending.unlink(missing_ok=True)


def snapshot_for_release(base, stage, store):
    marker = stage / '.rollback-generation'
    if marker.exists():
        name = regular_file(marker).read_text(encoding='ascii').strip()
        if not GENERATION.fullmatch(name):
            raise RuntimeError(f'Unexpected rollback generation for {stage}')
        generation = store / name
        private_dir(generation)
        manifest = regular_file(generation / 'sha256.json')
        hashes = json.loads(manifest.read_text(encoding='utf-8'))
        required = set(BACKUP_FILES) | {PLAYER_DB}
        if not required <= hashes.keys() <= required.union(OPTIONAL_BACKUP_FILES):
            raise RuntimeError(f'Incomplete rollback manifest: {manifest}')
        verify_snapshot(generation, hashes)
        return generation, hashes
    generation = new_generation(store)
    hashes = snapshot(base, generation)
    write_pointer(generation / 'sha256.json', json.dumps(hashes, indent=2))
    write_pointer(marker, generation.name)
    return generation, hashes


def prune_backups(store, retained):
    for entry in store.iterdir():
        if entry != retained and GENERATION.fullmatch(entry.name) and not entry.is_symlink():
            private_dir(entry)
            shutil.rmtree(entry)


def verify_live():
    for port in (9501, 9502, 9503):
        with urlopen(f'http://127.0.0.1:{port}/readyz', timeout=5) as response:
            if response.status != 200 or response.read() != b'ready\n':
                raise RuntimeError(f'Production service on port {port} is not ready')


def verify_stage_idle(stage):
    prefix = str(stage) + '/'
    for line in Path('/proc/self/mountinfo').read_text().splitlines():
        mount = line.split()[4]
        if mount == str(stage) or mount.startswith(prefix):
            raise RuntimeError(f'Release stage contains a mount: {mount}')

    for entry in Path('/proc').iterdir():
        if not entry.name.isdigit():
            continue
        refs = [entry / name for name in ('cwd', 'exe', 'root')]
        try:
            args = (entry / 'cmdline').read_bytes().split(b'\0')
            refs.extend((entry / 'fd').iterdir())
        except (FileNotFoundError, ProcessLookupError):
            continue
        for arg in args:
            path = os.fsdecode(arg)
            if path.startswith('-'):
                path = path.partition('=')[2]
            # The wrapper itself receives the release directory as a positional argument.
            if path.startswith(prefix):
                raise RuntimeError(f'Process {entry.name} still uses release stage {stage}')
        for ref in refs:
            try:
                path = os.readlink(ref).removesuffix(' (deleted)')
            except (FileNotFoundError, ProcessLookupError):
                continue
            if path == str(stage) or path.startswith(prefix):
                raise RuntimeError(f'Process {entry.name} still uses release stage {stage}')


def deploy(base, stage):
    import fcntl

    store = store_directory(base)
    with (store / 'lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        hook = validated_stage(base, stage)
        verify_live()
        rollback, hashes = snapshot_for_release(base, stage, store)
        current = store / 'current'
        if not current.exists() or regular_file(current).read_text(encoding='ascii').strip() != rollback.name:
            subprocess.run(
                [sys.executable, str(hook)], cwd=base, check=True,
                env={**os.environ, 'RF4_ROLLBACK_DIR': str(rollback)},
            )
        verify_live()
        verify_stage_idle(stage)
        verify_snapshot(rollback, hashes)
        write_pointer(current, rollback.name)
        print(f'Production verified, rollback retained at {rollback}', flush=True)
        prune_backups(store, rollback)
        shutil.rmtree(stage)
        print(f'Removed release stage and superseded backups for {stage.name}', flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('stage', type=Path)
    args = parser.parse_args()
    try:
        deploy(ROOT, args.stage)
    except (OSError, ValueError, RuntimeError, sqlite3.Error, subprocess.CalledProcessError) as error:
        parser.exit(1, f'{error}\n')


if __name__ == '__main__':
    main()
