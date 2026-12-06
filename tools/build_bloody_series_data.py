#!/usr/bin/env python3
"""Append Bloody Series 200 S4/0 to the signed-off 4.0.25034 production catalog."""
import argparse
from contextlib import closing
import hashlib
import json
from pathlib import Path
import sqlite3
import struct

from config_patch import decode, encode

SOURCE = "clas_20550"
SKU = "clas_20550_200"
NAME = "Bloody Series 200 S4/0"
IDENT = 16447
GOLD = 300
WIRE = (
    (1, "efb8a402d9562862277fa2a0da70310bac0a2310", 16445, 597528, 597601),
    (2, "6608735f4a07d4cd007f6928d127e67457d04f94", 12621, 143687, 143716),
    (3, "d870f4ba72bb5adacb70f377169caf3aefdc7c3e", 5028, 70709, 70745),
)


def short(s):
    data = s.encode("ascii")
    return bytes([len(data)]) + data


def wire_records(typ, data, record):
    if typ == 1:
        head = bytes.fromhex("01 f4 2e 00 00 07 19 00 00 90 41 cd cc cc 3f")
        if not record.startswith(head + struct.pack("<fBI", 70, 12, 4697) + short(SOURCE)):
            raise ValueError("Unexpected Bloody Series definition")
        reserves = [
            data[26638:26715].replace(struct.pack("<I", 163) + short("bclp_5289"),
                                      struct.pack("<I", i) + short(f"rf4_reserved_{i}"), 1)
            for i in (16445, 16446)  # Assigned in the separate Legacy Ti release.
        ]
        return b"".join(reserves) + head + struct.pack("<fBI", 200, 12, IDENT) + short(SKU) + record[len(head) + 9 + len(short(SOURCE)):]
    if typ == 2:
        metadata = record[5 + len(short(SOURCE)):]
        if len(metadata) != 13 or struct.unpack_from("<Q", metadata, 3)[0] != 52:
            raise ValueError("Unexpected Bloody Series metadata")
        return record[:5] + short(SKU) + metadata[:3] + struct.pack("<Q", GOLD) + metadata[11:]
    if record[5 + len(short(SOURCE)):] != struct.pack("<QQI", 0, 52, 1):
        raise ValueError("Unexpected Bloody Series global price")
    return record[:5] + short(SKU) + struct.pack("<QQI", 0, GOLD, 1)


def write_wire(source, output):
    index = json.loads((source / "index.json").read_text(encoding="utf-8"))
    for typ, digest, count, start, end in WIRE:
        name = f"type_{typ}.bin"
        raw = (source / name).read_bytes()
        if hashlib.sha1(raw).hexdigest() != digest or index["versions"][typ - 1] != digest:
            raise ValueError(f"{name} differs from the production baseline")
        data, head, filters = decode(raw)
        count_at = 2 + data[1]
        if data[0] != 3 or struct.unpack_from("<H", data, count_at)[0] != count or len(data) != struct.unpack_from("<Q", head, 5)[0]:
            raise ValueError(f"Invalid array in {name}")
        new_count = count + (3 if typ == 1 else 1)
        decoded = data[:count_at] + struct.pack("<H", new_count) + data[count_at+2:] + wire_records(typ, data, data[start:end])
        encoded = encode(decoded, head[:5] + struct.pack("<Q", len(decoded)), filters)
        encoded = encoded.ljust(len(raw), b"\0")
        if decode(encoded)[0] != decoded:
            raise ValueError(f"{name} could not be decoded after write")
        sha = hashlib.sha1(encoded).hexdigest()
        index["versions"][typ - 1] = sha
        index["types"][str(typ)] = {"sha1": sha, "bytes": len(encoded)}
        (output / name).write_bytes(encoded)
    (output / "index.json").write_text(json.dumps(index, indent=1) + "\n", encoding="utf-8")


def write_static(source, output):
    db_path = source.resolve().as_uri() + "?mode=ro"
    with closing(sqlite3.connect(db_path, uri=True)) as src, closing(sqlite3.connect(output)) as db:
        src.backup(db)
        with db:
            category, kind, brand, attrs = db.execute(
                "SELECT category,kind,brand,attrs_json FROM item_def WHERE numeric_id=4697 AND item_id=?", (SOURCE,)
            ).fetchone()
            attrs = json.loads(attrs)
            if (category, kind, brand, attrs["kngaaefkpka"]) != (12, "berserk", "brsrk_bloody", 1116471296):
                raise ValueError("Unexpected static definition for Bloody Series S4/0")
            attrs["kngaaefkpka"] = struct.unpack("<I", struct.pack("<f", 200))[0]
            db.execute("INSERT INTO item_def VALUES (?,?,?,?,?,?)", (IDENT, SKU, category, kind, brand, json.dumps(attrs)))
            db.execute("INSERT INTO item_catalog SELECT ?,?,?,kind,? FROM item_catalog WHERE item_id=?",
                       (SKU, NAME, NAME, IDENT, SOURCE))
            db.execute("INSERT INTO item_price SELECT ?,0,?,stock FROM item_price WHERE item_id=?", (SKU, GOLD, SOURCE))
            shelves = db.execute("INSERT INTO shop_item SELECT store_id,?,0,?,stock FROM shop_item WHERE item_id=?",
                                 (SKU, GOLD, SOURCE))
            if shelves.rowcount == 0:
                raise ValueError("Missing original hook shelves")
        if db.execute("PRAGMA integrity_check").fetchone() != ("ok",):
            raise ValueError("Static SQLite integrity check failed")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--wire", required=True, type=Path)
    parser.add_argument("--static", required=True, type=Path)
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    args.output.mkdir(parents=True)
    write_wire(args.wire, args.output)
    write_static(args.static, args.output / "static.sqlite3")
    print(f"Registered {SKU} ({IDENT}) at {GOLD / 100} gold")


if __name__ == "__main__":
    main()
