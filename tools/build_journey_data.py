#!/usr/bin/env python3
"""Generate the four ten-grade enhancement families into a fresh release directory."""

import argparse
import copy
import hashlib
import json
from pathlib import Path
import sqlite3
import struct
import subprocess
import tempfile

from build_venga_amethyst_data import ROOT, f32_bits, get_definition, short, u32
from config_patch import decode, encode


STONE_ID = 16448
STONE = "enhance_stone"
STONE_BASE = "material_tin_ingot"
BASE_ID = STONE_ID + 1
FAMILIES = {
    "elcon_6003": {"id": BASE_ID, "friction": (100, 400), "lock": (300, 800), "motor": (120, 300)},
    "boatr_10222_SBH80_100": {"id": 16459, "strength": (250, 550)},
    "spin_5691": {"id": 16469, "friction": (60, 250), "lock": (300, 500)},
    "carp_10140_13_4_50": {"id": 16479, "strength": (100, 400)},
}
# These replace only the rated factory part in that family's corresponding slot.
PARTS = {
    "reef_fb_cnvEG84": ("elcon_6003", "mlfjkaoicdn", "friction", "omghfmdfjpc", 16489),
    "rengine_2": ("elcon_6003", "dfjpnambjcj", "motor", "afmboidbbaj", 16499),
    "fricbrake_5836": ("spin_5691", "mlfjkaoicdn", "friction", "omghfmdfjpc", 16509),
}


def rating(limits, level):
    low, high = limits
    # Work in integral kilograms. Half-up rounding to the nearest 5 kg.
    return 5 * ((2 * (low * 9 + (high - low) * (level - 1)) + 45) // 90)


def journal(db):
    ident, cat, kind, brand, stone = get_definition(db, STONE_BASE)
    if stone["chfafilgifj"] != STONE_BASE:
        raise ValueError("Unexpected material resource key")
    stone["chfafilgifj"] = STONE
    catalog_kind, = db.execute("SELECT kind FROM item_catalog WHERE item_id=?", (STONE_BASE,)).fetchone()
    rows = [{"source": ident, "id": STONE_ID, "key": STONE,
             "edits": [{"path": "iofbjlaadfg", "old": ident, "value": STONE_ID},
                       {"path": "nhjofmmmngl", "old": STONE_BASE, "value": STONE},
                       {"path": "chfafilgifj", "old": STONE_BASE, "value": STONE}],
             "def": (STONE_ID, STONE, cat, kind, brand, json.dumps(stone, ensure_ascii=False)),
             "catalog": (STONE, "Enhancement Stone", "强化石", catalog_kind, STONE_ID)}]
    stock_parts = {}
    for source in (*FAMILIES, *PARTS):
        ident, cat, kind, brand, stock = get_definition(db, source)
        label, label_zh, catalog_kind = db.execute("SELECT name,name_zh,kind FROM item_catalog WHERE item_id=?", (source,)).fetchone()
        for level in range(1, 11):
            target = f"{source}_plus{level}"
            attrs = copy.deepcopy(stock)
            if source in FAMILIES:
                family = FAMILIES[source]
                first = family["id"]
            else:
                parent, _, _, _, first = PARTS[source]
                family = FAMILIES[parent]
            new_id = first + level - 1
            changes = [{"path": "iofbjlaadfg", "old": ident, "value": new_id},
                       {"path": "nhjofmmmngl", "old": source, "value": target}]

            def set_attr(container, name, value, prefix=""):
                changes.append({"path": prefix + name, "old": container[name], "value": value})
                container[name] = value

            if source in PARTS:
                _, _, stat, prop, _ = PARTS[source]
                set_attr(attrs, prop, f32_bits(rating(family[stat], level)))
            elif cat == 3:
                set_attr(attrs, "kngaaefkpka", f32_bits(rating(family["strength"], level)))
            elif cat == 6:
                for part, (parent, slot, stat, prop, _) in PARTS.items():
                    if parent != source:
                        continue
                    if attrs[slot]["nhjofmmmngl"] != part or attrs[slot]["iofbjlaadfg"] != 0:
                        raise ValueError(f"Unrecognized factory {slot} in {source}")
                    set_attr(attrs[slot], prop, f32_bits(rating(family[stat], level)), slot + ".")
                    set_attr(attrs[slot], "nhjofmmmngl", f"{part}_plus{level}", slot + ".")
                    stock_parts.setdefault(target, []).append((attrs[slot]["mgkfaekpnoj"], f"{part}_plus{level}"))
                # The server uses this scalar for static queries. Client reels carry the
                # actual locked rating in their instance, freshly built from reel_strength.
                attrs["kngaaefkpka"] = f32_bits(rating(family["lock"], level))
            else:
                raise ValueError(f"Unexpected equipment type {cat}")
            rows.append({"source": ident, "id": new_id, "edits": changes, "source_key": source, "key": target,
                         "def": (new_id, target, cat, kind, brand, json.dumps(attrs, ensure_ascii=False)),
                         "catalog": (target, f"{label} Enhanced +{level}", f"{label_zh} 强化版 +{level}", catalog_kind, new_id)})
    return rows, stock_parts


def merge_static(db, rows):
    for row in rows:
        for table, cols, record in (
            ("item_def", "numeric_id,item_id,category,kind,brand,attrs_json", row["def"]),
            ("item_catalog", "item_id,name,name_zh,kind,numeric_id", row["catalog"]),
        ):
            seen = db.execute(f"SELECT {cols} FROM {table} WHERE item_id=? OR numeric_id=?", (row["key"], row["id"])).fetchall()
            if seen:
                if seen != [record]:
                    raise ValueError(f"Conflicting {table} definition for {row['key']}")
            else:
                marks = ",".join("?" * len(record))
                db.execute(f"INSERT INTO {table}({cols}) VALUES ({marks})", record)
    ver, = db.execute("PRAGMA user_version").fetchone()
    db.execute(f"PRAGMA user_version={ver}")


def build_wire(source, output, rows):
    index = json.loads((source / "index.json").read_text(encoding="utf-8"))
    with tempfile.TemporaryDirectory(prefix="rf4-journey-wire-") as scratch:
        scratch = Path(scratch)
        for typ in (1, 2):
            name = f"type_{typ}.bin"
            packed = (source / name).read_bytes()
            if hashlib.sha1(packed).hexdigest() != index["versions"][typ - 1]:
                raise ValueError(f"{name} does not match index.json")
            data, header, filters = decode(packed)
            if len(data) != struct.unpack_from("<Q", header, 5)[0]:
                raise ValueError(f"Unexpected declared size in {name}")
            if typ == 1:
                raw, plan, result = (scratch / n for n in ("raw", "plan.json", "result"))
                raw.write_bytes(data)
                plan.write_text(json.dumps([{key: row[key] for key in ("source", "id", "edits")} for row in rows]), encoding="utf-8")
                subprocess.run(["go", "run", "./tools/journeywire", str(raw), str(plan), str(result)], cwd=ROOT, check=True)
                updated = result.read_bytes()
            else:
                pos = 2 + data[1]
                count = struct.unpack_from("<H", data, pos)[0]
                records = b"".join(b"\x01" + u32(500) + short(row["key"]) + bytes(13) for row in rows)
                if all(short(row["key"]) not in data for row in rows):
                    updated = data[:pos] + struct.pack("<H", count + len(rows)) + data[pos + 2:] + records
                elif data.count(records) == 1:
                    updated = data
                else:
                    raise ValueError("Unexpected product metadata baseline")
            if updated != data:
                packed = encode(updated, header[:5] + struct.pack("<Q", len(updated)), filters).ljust(len(packed), b"\0")
            if decode(packed)[0] != updated:
                raise ValueError(f"Re-reading {name} returned different data")
            (output / name).write_bytes(packed)
            digest = hashlib.sha1(packed).hexdigest()
            index["types"][str(typ)] = {"sha1": digest, "bytes": len(packed)}
            index["versions"][typ - 1] = digest
    (output / "index.json").write_bytes((json.dumps(index, indent=1) + "\n").encode())


def write_specs(strength_path, compat_path, output, stock_parts):
    strength = json.loads(strength_path.read_text(encoding="utf-8"))
    compat = json.loads(compat_path.read_text(encoding="utf-8"))
    for base, family in FAMILIES.items():
        if "lock" not in family:
            continue
        for level in range(1, 11):
            sku = f"{base}_plus{level}"
            original = strength["reels"][base]
            spec = {**original, "base_drag": rating(family["friction"], level),
                    "root_spec": rating(family["lock"], level), "tier": "enhanced",
                    "model": f"{original['model']} Enhanced +{level}"}
            if "motor" in family:
                spec["cap_motor_lock_at_root"] = True
            strength["reels"][sku] = spec
            parts = copy.deepcopy(compat[base])
            for category, part in stock_parts[sku]:
                parts[str(category)] = [part, *parts.get(str(category), [])]
            compat[sku] = parts
    for name, document in (("reel_strength.json", strength), ("compat_parts.json", compat)):
        (output / name).write_bytes((json.dumps(document, indent=1, ensure_ascii=False) + "\n").encode())


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--wire", type=Path, default=ROOT / "internal/gameserver/assets/config_wire")
    parser.add_argument("--static", type=Path, default=ROOT / "server_data/static.sqlite3")
    parser.add_argument("--strength", type=Path, default=ROOT / "internal/gameserver/assets/reel_strength.json")
    parser.add_argument("--compat", type=Path, default=ROOT / "server_data/compat_parts.json")
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=False)
    with sqlite3.connect(args.static.resolve().as_uri() + "?mode=ro", uri=True) as source, sqlite3.connect(args.output / "static.sqlite3") as db:
        source.backup(db)
        rows, parts = journal(source)
        merge_static(db, rows)
    build_wire(args.wire, args.output, rows)
    write_specs(args.strength, args.compat, args.output, parts)


if __name__ == "__main__":
    main()
