#!/usr/bin/env python3
"""Send a colored maintenance notice to all online RF4 sessions and wait before restarting."""

import argparse
from contextlib import closing
import json
from pathlib import Path
import sqlite3
import time
from uuid import uuid4


def announce(database, changes, countdown=60):
    changes = ' '.join(changes.split())
    if not changes:
        raise ValueError('Provide the fixes or changes in this release.')
    delay = '1 分钟' if countdown == 60 else f'{countdown} 秒'
    message = f'【维护公告】{changes}。预计 {delay}后重启，连接将短暂中断。'
    notice_id = uuid4().hex
    receipt_key = 'system-notice:' + notice_id
    payload = json.dumps({
        'op': 'broadcast', 'text': message, 'notice_id': notice_id,
    }, ensure_ascii=False)
    uri = database.resolve(strict=True).as_uri() + '?mode=rw'
    with closing(sqlite3.connect(uri, uri=True, timeout=8)) as db:
        with db:
            row = db.execute('INSERT INTO admin_queue(payload, created_ts) VALUES(?, ?)', (payload, time.time()))
            queue_id = row.lastrowid
        deadline = time.monotonic() + 15
        while True:
            receipt = db.execute('SELECT v FROM kv WHERE k=?', (receipt_key,)).fetchone()
            if receipt is not None:
                with db:
                    db.execute('DELETE FROM kv WHERE k=?', (receipt_key,))
                break
            if time.monotonic() >= deadline:
                with db:
                    db.execute('DELETE FROM admin_queue WHERE id=? AND payload=?', (queue_id, payload))
                raise RuntimeError('The running gameserver did not confirm an official system notice.')
            time.sleep(0.25)
    print(f'Official maintenance notice sent to {receipt[0]} online sessions. Waiting {countdown} seconds before restart.',
          flush=True)
    time.sleep(countdown)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--database', type=Path, required=True)
    parser.add_argument('--changes', required=True, help='Fixes or changes to announce')
    parser.add_argument('--countdown', type=int, default=60)
    args = parser.parse_args()
    if args.countdown <= 0:
        parser.error('The countdown must be positive.')
    try:
        announce(args.database, args.changes, args.countdown)
    except (OSError, ValueError, RuntimeError, sqlite3.Error) as error:
        parser.exit(1, f'{error}\n')


if __name__ == '__main__':
    main()
