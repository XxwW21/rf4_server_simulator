#!/usr/bin/env python3
"""Generate the Venga Amethyst catalog from the repository's 4.0.25034 baseline."""

import argparse
import hashlib
import json
from pathlib import Path
import sqlite3
import struct

from config_patch import decode, encode


ROOT = Path(__file__).resolve().parents[1]
STOCK = "spin_5372"
REEL = "spin_5372_amethyst"
NAME = "Venga Amethyst 30000"
STOCK_FAMILY = "beluga_venga_platinum"
FAMILY = "beluga_venga_amethyst"
REEL_ID = 16441
PARTS = (
    # Source SKU, custom SKU, slot in reel definition, category, wire class and display name.
    ("BLG_Spool_VengaPLT10000", "BLG_Spool_VengaAM30000", "dlfjnokncfl", 8, 12043, NAME + " Spool"),
    ("blg_fb_sp_70", "blg_fb_venga_am100", "mlfjkaoicdn", 9, 12033, "Venga Amethyst 100 kg Drag Washer"),
    ("RGM_BLG_Venga_10000", "RGM_BLG_Venga_AM460", "oiaplokhcii", 52, 12037, "Venga Amethyst 4.6:1 Main Gear"),
)


def u32(value):
    return struct.pack("<I", value)


def f32_bits(value):
    return struct.unpack("<I", struct.pack("<f", value))[0]


def short(value):
    value = value.encode("ascii")
    return bytes([len(value)]) + value


def replace_once(raw, old, new):
    if raw.count(old) != 1:
        raise ValueError(f"Expected one occurrence of {old!r}")
    return raw.replace(old, new, 1)


def get_definition(db, sku):
    row = db.execute("SELECT numeric_id, category, kind, brand, attrs_json FROM item_def WHERE item_id=?", (sku,)).fetchone()
    if row is None:
        raise ValueError(f"Missing equipment definition {sku}")
    ident, category, kind, brand, attrs = row
    return ident, category, kind, brand, json.loads(attrs)


def modifications(db):
    stock_spool = get_definition(db, "spool_200079")[-1]  # Furia 30000 capacity and spool dimensions.
    geometry = ("gkfbafmbpam", "djcepbpigpe", "ciichedlnjh", "boejfeemeej")
    return ({key: stock_spool[key] for key in geometry},
            {"omghfmdfjpc": f32_bits(100)}, {"dpgbopbanal": f32_bits(4.6)})


def add_static(db, updates):
    def insert(old, item, ident, category, kind, brand, attrs, name):
        row = db.execute("SELECT item_id FROM item_def WHERE numeric_id=?", (ident,)).fetchone()
        if row is not None:
            existing = get_definition(db, item) if row == (item,) else None
            catalog = db.execute("SELECT name, name_zh, numeric_id FROM item_catalog WHERE item_id=?", (item,)).fetchone()
            if existing != (ident, category, kind, brand, attrs) or catalog != (name, name, ident):
                raise ValueError(f"Catalog ID {ident} conflicts with {item}")
            return
        db.execute("INSERT INTO item_def VALUES (?, ?, ?, ?, ?, ?)",
                   (ident, item, category, kind, brand, json.dumps(attrs, ensure_ascii=False)))
        result = db.execute("INSERT INTO item_catalog(item_id, name, name_zh, kind, numeric_id) "
                            "SELECT ?, ?, ?, kind, ? FROM item_catalog WHERE item_id=?",
                            (item, name, name, ident, old))
        if result.rowcount != 1:
            raise ValueError(f"Missing item catalog row {old}")

    _, category, kind, _, attrs = get_definition(db, STOCK)
    attrs["gkfbafmbpam"] = updates[0]["gkfbafmbpam"]
    attrs["kngaaefkpka"] = f32_bits(300)
    for offset, ((old, sku, slot, part_category, _, name), changes) in enumerate(zip(PARTS, updates), 1):
        _, actual, part_kind, brand, part_attrs = get_definition(db, old)
        if actual != part_category or attrs[slot]["nhjofmmmngl"] != old:
            raise ValueError(f"Unexpected factory part {old}")
        attrs[slot].update(changes, nhjofmmmngl=sku)
        part_attrs.update(changes)
        insert(old, sku, REEL_ID + offset, part_category, part_kind, brand, part_attrs, name)
    insert(STOCK, REEL, REEL_ID, category, kind, FAMILY, attrs, NAME)


def equipment_records(data, db, updates):
    # These spans are for the signed-off stock type 1 blob. Check the SHA and array boundary first.
    stock_reel = data[1877849:1878359]
    reel = replace_once(stock_reel, u32(13754) + short(STOCK), u32(REEL_ID) + short(REEL))
    reel = replace_once(reel, short(STOCK_FAMILY), short(FAMILY))
    if reel[:7] != b"\x01" + u32(12035) + bytes([1, 7]):
        raise ValueError("Unexpected Venga reel header")
    reel = reel[:6] + bytes([updates[0]["gkfbafmbpam"]]) + reel[7:]
    parts = []
    for offset, (part, fields, span) in enumerate(zip(PARTS, updates, ((108088, 108164), (100840, 100908), (1522052, 1522132))), 1):
        old, sku, _, category, wire_class, _ = part
        old_id, _, _, _, original = get_definition(db, old)
        left, right = span
        record = data[left:right]
        definition_key = short(old)
        head = b"\x01" + u32(wire_class)
        if not record.startswith(head):
            raise ValueError(f"Unexpected record class for {old}")
        props = {
            8: ("gkfbafmbpam", "dhlkahnodoo", "djcepbpigpe", "ciichedlnjh", "boejfeemeej"),
            9: ("omghfmdfjpc",),
            52: ("dpgbopbanal", "ihpehdcihnk"),
        }[category]
        width = lambda k, v: bytes([v]) if k == "gkfbafmbpam" else u32(v)
        old_props = b"".join(width(k, original[k]) for k in props)
        new_props = b"".join(width(k, fields.get(k, original[k])) for k in props)
        old_prefix = head + old_props + bytes([category])
        new_prefix = head + new_props + bytes([category])
        parts.append(replace_once(record, old_prefix + u32(old_id) + definition_key,
                                  new_prefix + u32(REEL_ID + offset) + short(sku)))
        reel = replace_once(reel, old_prefix + u32(0) + definition_key,
                            new_prefix + u32(0) + short(sku))

    return [reel, *parts]


def add_wire(db, source, output, updates):
    index = json.loads((source / "index.json").read_text(encoding="utf-8"))
    for number, sha, count, end in ((1, "ec663d5fd56fc8f33dbff18bb461b8fedce3e843", 16441, 2260004),
                                    (2, "9ba52afa2d010dedb176420f21756a853c78354d", 12617, 418778)):
        name = f"type_{number}.bin"
        packed = (source / name).read_bytes()
        digest = hashlib.sha1(packed).hexdigest()
        if digest != index["versions"][number - 1]:
            raise ValueError(f"{name} does not match its catalog index")
        data, header, filters = decode(packed)
        count_at = 2 + data[1]
        file_end = struct.unpack_from("<Q", header, 5)[0]
        existing = struct.unpack_from("<H", data, count_at)[0]
        if data[0] != 3 or file_end < end or any(data[file_end:]):
            raise ValueError(f"Unexpected {name} array boundary")
        if number == 1:
            records = equipment_records(data, db, updates)
        else:
            # Type 2 carries catalog metadata. Zero the valuation and store flags for these SKUs.
            records = [b"\x01" + u32(500) + short(sku) + bytes(13) for sku in (REEL, *(p[1] for p in PARTS))]
        decoded = (data[:count_at] + struct.pack("<H", count + len(records))
                   + data[count_at + 2:end] + b"".join(records))
        if digest != sha and (existing != count + len(records) or data[:file_end] != decoded):
            raise ValueError(f"{name} differs from the stock and Venga 4.0.25034 build inputs")
        payload = encode(decoded, header[:5] + struct.pack("<Q", len(decoded)), filters)
        payload += b"\x00" * max(0, len(packed) - len(payload))
        if decode(payload)[0] != decoded:
            raise ValueError(f"Failed to re-read {name}")
        digest = hashlib.sha1(payload).hexdigest()
        index["types"][str(number)] = {"sha1": digest, "bytes": len(payload)}
        index["versions"][number - 1] = digest
        (output / name).write_bytes(payload)
    (output / "index.json").write_text(json.dumps(index, indent=1) + "\n", encoding="utf-8")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--wire", type=Path, default=ROOT / "internal/gameserver/assets/config_wire")
    parser.add_argument("--static", type=Path, default=ROOT / "server_data")
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=False)
    source = (args.static / "static.sqlite3").resolve().as_uri() + "?mode=ro"
    with sqlite3.connect(source, uri=True) as original, sqlite3.connect(args.output / "static.sqlite3") as db:
        updates = modifications(original)
        add_wire(original, args.wire, args.output, updates)
        original.backup(db)
        with db:
            add_static(db, updates)
        if db.execute("PRAGMA integrity_check").fetchone() != ("ok",):
            raise ValueError("The amended static catalog failed integrity_check")
    compat = json.loads((args.static / "compat_parts.json").read_text(encoding="utf-8"))
    compat[REEL] = {**compat[STOCK]}
    for _, sku, _, cat, _, _ in PARTS:
        compat[REEL][str(cat)] = [sku, *compat[STOCK][str(cat)]]
    (args.output / "compat_parts.json").write_text(json.dumps(compat, indent=1) + "\n", encoding="utf-8")
    print(f"Built {REEL} and its three factory parts, IDs {REEL_ID}–{REEL_ID + 3}")


if __name__ == "__main__":
    main()
