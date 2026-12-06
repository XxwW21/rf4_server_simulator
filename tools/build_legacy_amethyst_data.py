#!/usr/bin/env python3
"""Register Legacy Ti Amethyst in the reserved slots of the Bloody Series production catalog."""

import argparse
import hashlib
import json
from pathlib import Path
import sqlite3
import struct

from build_venga_amethyst_data import f32_bits, get_definition, replace_once, short, u32
from config_patch import decode, encode


ROOT = Path(__file__).resolve().parents[1]
STOCK_ROD = 'carp_10140_13_4_50'
STOCK_GUIDE = 'kf_ts_sic_feeder'
ROD = STOCK_ROD + '_amethyst'
GUIDE = STOCK_GUIDE + '_amethyst'
ROD_NAME = 'Legacy Ti 13-4.50 Amethyst'
GUIDE_NAME = 'KGF Ti SiC Amethyst Guide Set'
ROD_ID = 16445
PARTS = ((STOCK_ROD, ROD, ROD_NAME, ROD_ID), (STOCK_GUIDE, GUIDE, GUIDE_NAME, ROD_ID + 1))
STRENGTH = 'kngaaefkpka'
GUIDE_SLOT = 'ddbadcmdkcl'


def add_static(db):
    for stock, sku, name, number in PARTS:
        _, category, kind, brand, attrs = get_definition(db, stock)
        if stock == STOCK_ROD:
            if attrs[GUIDE_SLOT]['nhjofmmmngl'] != STOCK_GUIDE:
                raise ValueError('Unexpected Legacy Ti factory guide')
            attrs[GUIDE_SLOT]['nhjofmmmngl'] = GUIDE
            attrs[STRENGTH] = f32_bits(230)
        existing = db.execute('SELECT item_id FROM item_def WHERE numeric_id=?', (number,)).fetchone()
        if existing is not None:
            catalog = db.execute('SELECT name,name_zh,numeric_id FROM item_catalog WHERE item_id=?', (sku,)).fetchone()
            if existing != (sku,) or get_definition(db, sku) != (number, category, kind, brand, attrs) or catalog != (name, name, number):
                raise ValueError(f'Catalog ID {number} conflicts with {sku}')
            continue
        db.execute('INSERT INTO item_def VALUES (?,?,?,?,?,?)',
                   (number, sku, category, kind, brand, json.dumps(attrs, ensure_ascii=False)))
        inserted = db.execute('INSERT INTO item_catalog (item_id,name,name_zh,kind,numeric_id) '
                              'SELECT ?,?,?,kind,? FROM item_catalog WHERE item_id=?', (sku, name, name, number, stock))
        if inserted.rowcount != 1:
            raise ValueError(f'Missing catalog row {stock}')


def equipment_records(data, stock_attrs):
    # Fully decoded record spans in the pinned 4.0.25034 type-1 catalog.
    rod, guide = data[500100:500492], data[1114687:1114743]
    if rod[:5] != b'\x01' + u32(12046) or guide[:5] != b'\x01' + u32(12049):
        raise ValueError('Unexpected factory rod and guide classes')
    rod = replace_once(rod, u32(4082) + short(STOCK_ROD), u32(ROD_ID) + short(ROD))
    rod = replace_once(rod, short(STOCK_GUIDE), short(GUIDE))
    rod = replace_once(rod, u32(stock_attrs[STRENGTH]), u32(f32_bits(230)))
    guide = replace_once(guide, u32(8393) + short(STOCK_GUIDE), u32(ROD_ID + 1) + short(GUIDE))
    return [rod, guide]


def add_wire(source, output, attrs):
    index = json.loads((source / 'index.json').read_text(encoding='utf-8'))
    for number, original, count in (
        (1, '7de8a6d269ca95ee20eef2ce4e209328f419dd88', 16448),
        (2, '261172a69d9b6812d741ebf39894cc9dea026bc0', 12622),
    ):
        name = f'type_{number}.bin'
        packed = (source / name).read_bytes()
        digest = hashlib.sha1(packed).hexdigest()
        if digest != original or digest != index['versions'][number - 1]:
            raise ValueError(f'{name} does not match the production baseline')
        data, header, filters = decode(packed)
        count_at = 2 + data[1]
        if (data[0] != 3 or struct.unpack_from('<H', data, count_at)[0] != count
                or struct.unpack_from('<Q', header, 5)[0] != len(data)):
            raise ValueError(f'Invalid {name} array')
        if number == 1:
            reserve = data[26638:26715]
            slots = b''.join(
                replace_once(reserve, u32(163) + short('bclp_5289'),
                             u32(ident) + short(f'rf4_reserved_{ident}'))
                for ident in (ROD_ID, ROD_ID + 1)
            )
            decoded = replace_once(data, slots, b''.join(equipment_records(data, attrs)))
        else:
            # Type 2 registers the names while keeping store flags and price at zero.
            entries = [b'\x01' + u32(500) + short(sku) + bytes(13) for sku in (ROD, GUIDE)]
            decoded = (data[:count_at] + struct.pack('<H', count + len(entries))
                       + data[count_at + 2:] + b''.join(entries))
        result = encode(decoded, header[:5] + struct.pack('<Q', len(decoded)), filters)
        result += bytes(max(0, len(packed) - len(result)))
        if decode(result)[0] != decoded:
            raise ValueError(f'{name} does not round-trip')
        digest = hashlib.sha1(result).hexdigest()
        index['types'][str(number)] = {'sha1': digest, 'bytes': len(result)}
        index['versions'][number - 1] = digest
        (output / name).write_bytes(result)
    (output / 'index.json').write_text(json.dumps(index, indent=1) + '\n', encoding='utf-8')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--wire', type=Path, default=ROOT / 'internal/gameserver/assets/config_wire')
    parser.add_argument('--static', type=Path, default=ROOT / 'server_data/static.sqlite3')
    parser.add_argument('--output', type=Path, required=True)
    arguments = parser.parse_args()
    arguments.output.mkdir(parents=True)
    with sqlite3.connect(arguments.static.resolve().as_uri() + '?mode=ro', uri=True) as source:
        add_wire(arguments.wire, arguments.output, get_definition(source, STOCK_ROD)[-1])
        with sqlite3.connect(arguments.output / 'static.sqlite3') as target:
            source.backup(target)
            with target:
                add_static(target)
            if target.execute('PRAGMA integrity_check').fetchone() != ('ok',):
                raise ValueError('Candidate static catalog integrity check failed')
    print(f'{ROD_NAME} ({ROD_ID}) with {GUIDE_NAME} ({ROD_ID + 1})')


if __name__ == '__main__':
    main()
