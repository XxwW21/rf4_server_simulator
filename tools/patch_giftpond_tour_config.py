#!/usr/bin/env python
"""Add the Gift Pond fishing-tour product and its native offer block.

This patches the two config_wire blobs served by gameserver:

* type_1: a type-12055 fishing-tour product bound to level_ban.
* type_6: the level_ban type-209 map record's f8 offer array, containing one
  type-1505 object: (map, game minutes, silver price, gold price).

The operation is idempotent and keeps the uncompressed blob size unchanged.
Run with --check to verify an already-patched tree without writing files.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import struct
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import config_patch as wire  # noqa: E402


ROOT = Path(__file__).resolve().parents[1]
CONFIG_DIR = ROOT / "internal" / "gameserver" / "assets" / "config_wire"
INDEX = CONFIG_DIR / "index.json"

MAP_KEY = "level_ban"
PRODUCT_ID = "tour_gift_pond_30"
BRAND_ID = "admin_gift_pond"
DURATION_GAME_MIN = 720  # 24x game time => 30 real minutes
SILVER_PRICE = 10_000_000  # cents => 100,000 displayed silver
GOLD_PRICE = 500  # cents => 5 displayed gold

TYPE_TOUR_PRODUCT = 12055
TYPE_LOCATION = 209
TYPE_TOUR_OFFER = 1505
PRODUCT_CATEGORY = 39
TOUR_PRODUCT_TAIL = bytes.fromhex(
    "00000000000000000000000000400001ff01"
)


def enc_str(value: str) -> bytes:
    raw = value.encode("ascii")
    if len(raw) >= 0x100:
        raise ValueError(f"config string too long: {value!r}")
    return bytes([len(raw)]) + raw


def dec_str(data: bytes | bytearray, pos: int) -> tuple[str, int]:
    size = data[pos]
    pos += 1
    if size == 0xFF:
        return "", pos
    return bytes(data[pos : pos + size]).decode("ascii"), pos + size


def patch_type1(data: bytes) -> tuple[bytes, bool]:
    out = bytearray(data)
    present = out.find(PRODUCT_ID.encode("ascii")) >= 0
    if present:
        return bytes(out), False

    source_at = out.find(b"tour_norw_sea_120")
    if source_at < 0:
        raise RuntimeError("source product tour_norw_sea_120 not found")
    type_bytes = struct.pack("<I", TYPE_TOUR_PRODUCT)
    source = out.rfind(type_bytes, 0, source_at)
    if source < 0 or source_at - source > 96:
        raise RuntimeError("could not locate the source fishing-tour record")

    pos = source + 4
    ticket_type = out[pos]
    pos += 1
    source_map, pos = dec_str(out, pos)
    duration = struct.unpack_from("<I", out, pos)[0]
    pos += 4
    category = out[pos]
    pos += 1
    source_numeric_id = struct.unpack_from("<I", out, pos)[0]
    pos += 4
    source_name, pos = dec_str(out, pos)
    description_flag = out[pos]
    pos += 1
    if description_flag != 0xFF:
        description, pos = dec_str(out, pos)
    else:
        description = None
    brand, pos = dec_str(out, pos)
    tail = bytes(out[pos : pos + len(TOUR_PRODUCT_TAIL)])

    if (
        ticket_type != 5
        or source_map != "level_012_north_sea"
        or duration != 7200
        or category != PRODUCT_CATEGORY
        or source_numeric_id != 15427
        or source_name != "tour_norw_sea_120"
        or description is not None
        or brand != "admin_north_sea"
        or tail != TOUR_PRODUCT_TAIL
    ):
        raise RuntimeError("unexpected source fishing-tour record shape")

    numeric_id = 16434

    product = b"".join(
        (
            type_bytes,
            bytes([5]),
            enc_str(MAP_KEY),
            struct.pack("<I", DURATION_GAME_MIN),
            bytes([PRODUCT_CATEGORY]),
            struct.pack("<I", numeric_id),
            enc_str(PRODUCT_ID),
            b"\xff",
            enc_str(BRAND_ID),
            TOUR_PRODUCT_TAIL,
        )
    )

    end = len(out.rstrip(b"\x00"))
    if end + len(product) > len(out) or any(out[end : end + len(product)]):
        raise RuntimeError("type_1 has no zero-padded space for the new record")
    out[end : end + len(product)] = product
    return bytes(out), True


def find_location_record(data: bytes | bytearray, map_key: str) -> int:
    type_bytes = struct.pack("<I", TYPE_LOCATION)
    pos = -1
    while True:
        pos = data.find(type_bytes, pos + 1)
        if pos < 0:
            raise RuntimeError(f"{map_key} type-209 record not found")
        cur = pos + 4
        name, cur = dec_str(data, cur)
        if name == map_key:
            return pos


def offer_prefix(data: bytes | bytearray, record: int) -> tuple[int, bytes]:
    pos = record + 4
    _, pos = dec_str(data, pos)
    pos += 4  # f1
    pos += 1  # f2
    pos += 5 * 8  # f3..f7
    return pos, bytes(data[pos : pos + 5])


def patch_type6(data: bytes) -> tuple[bytes, bool]:
    out = bytearray(data)
    record = find_location_record(out, MAP_KEY)
    f8, current = offer_prefix(out, record)
    if current[:1] == b"\x01":
        verify_type6(data)
        return bytes(out), False
    if current[:1] != b"\x00":
        raise RuntimeError("level_ban has an unexpected f8 offer marker")

    offer = b"".join(
        (
            b"\x01",
            struct.pack("<I", TYPE_TOUR_OFFER),
            enc_str(MAP_KEY),
            struct.pack("<I", DURATION_GAME_MIN),
            struct.pack("<Q", SILVER_PRICE),
            struct.pack("<Q", GOLD_PRICE),
        )
    )
    original_len = len(out)
    out[f8 : f8 + 1] = offer
    grow = len(offer) - 1
    if grow:
        end = len(out.rstrip(b"\x00"))
        if end + grow > original_len:
            raise RuntimeError("type_6 has no zero padding to preserve blob length")
        del out[end : end + grow]
    return bytes(out), True


def verify_type1(data: bytes) -> None:
    if data.find(PRODUCT_ID.encode("ascii")) < 0:
        raise RuntimeError("type_1 product is missing")
    if not data.rstrip(b"\x00").endswith(TOUR_PRODUCT_TAIL):
        raise RuntimeError("type_1 product tail is not the final record bytes")


def verify_type6(data: bytes) -> None:
    record = find_location_record(data, MAP_KEY)
    f8, _ = offer_prefix(data, record)
    if data[f8] != 1:
        raise RuntimeError("type_6 level_ban offer array is empty")
    pos = f8 + 1
    if struct.unpack_from("<I", data, pos)[0] != TYPE_TOUR_OFFER:
        raise RuntimeError("type_6 offer is not type 1505")
    pos += 4
    name, pos = dec_str(data, pos)
    duration = struct.unpack_from("<I", data, pos)[0]
    pos += 4
    silver = struct.unpack_from("<Q", data, pos)[0]
    pos += 8
    gold = struct.unpack_from("<Q", data, pos)[0]
    if (name, duration, silver, gold) != (
        MAP_KEY,
        DURATION_GAME_MIN,
        SILVER_PRICE,
        GOLD_PRICE,
    ):
        raise RuntimeError("type_6 offer values do not match the expected ticket")


def rewrite_blob(path: Path, data: bytes, check: bool) -> tuple[str, int, bool]:
    raw = path.read_bytes()
    decoded, header, filters = wire.decode(raw)
    changed = False
    if path.name == "type_1.bin":
        decoded, changed = patch_type1(decoded)
        verify_type1(decoded)
    elif path.name == "type_6.bin":
        decoded, changed = patch_type6(decoded)
        verify_type6(decoded)
    else:
        raise ValueError(path)

    blob = wire.encode(decoded, header, filters)
    digest = hashlib.sha1(blob).hexdigest()
    if not check and changed:
        tmp = path.with_suffix(path.suffix + ".tmp")
        tmp.write_bytes(blob)
        tmp.replace(path)
    return digest, len(blob), changed


def update_index(entries: dict[str, tuple[str, int]]) -> None:
    index = json.loads(INDEX.read_text(encoding="utf-8"))
    for typ, (digest, size) in entries.items():
        index["types"][typ]["sha1"] = digest
        index["types"][typ]["bytes"] = size
        index["versions"][int(typ) - 1] = digest
    INDEX.write_text(
        json.dumps(index, ensure_ascii=False, indent=1) + "\n",
        encoding="utf-8",
    )


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()

    entries: dict[str, tuple[str, int]] = {}
    for typ in ("1", "6"):
        digest, size, changed = rewrite_blob(
            CONFIG_DIR / f"type_{typ}.bin", b"", args.check
        )
        entries[typ] = (digest, size)
        print(f"type_{typ}.bin sha1={digest} bytes={size} changed={changed}")

    if not args.check:
        update_index(entries)
        print(f"updated {INDEX}")
    else:
        index = json.loads(INDEX.read_text(encoding="utf-8"))
        for typ, (digest, size) in entries.items():
            row = index["types"][typ]
            if row["sha1"] != digest or row["bytes"] != size:
                raise RuntimeError(f"index.json is stale for type_{typ}")
        print("index.json matches patched blobs")


if __name__ == "__main__":
    main()
