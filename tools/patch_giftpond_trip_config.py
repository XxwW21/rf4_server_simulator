#!/usr/bin/env python
"""Enable the client fishing-trip banner for the Gift Pond map.

The map roster is stored in type_6.bin. North Sea and Copper Lake, the two
existing fishing-trip maps, have three non-zero map options. Gift Pond has
none, so the client renders it as an ordinary free map and sends 1/14
without opening the 3/38 plane-ticket offer.
"""

from __future__ import annotations

import hashlib
import json
import lzma
from pathlib import Path
import struct


ROOT = Path(__file__).resolve().parents[1]
CONFIG_DIR = ROOT / "internal" / "gameserver" / "assets" / "config_wire"
TYPE6 = CONFIG_DIR / "type_6.bin"
INDEX = CONFIG_DIR / "index.json"
MAP_KEY = b"level_ban"
TRIP_OPTIONS = (3290, 15990, 17990)


def decode(raw: bytes) -> tuple[bytes, bytes, list[dict]]:
    props = raw[0]
    dict_size = int.from_bytes(raw[1:5], "little")
    filters = [{
        "id": lzma.FILTER_LZMA1,
        "dict_size": dict_size,
        "lc": props % 9,
        "lp": (props // 9) % 5,
        "pb": props // 45,
    }]
    data = lzma.LZMADecompressor(
        format=lzma.FORMAT_RAW,
        filters=filters,
    ).decompress(raw[13:])
    return data, raw[:13], filters


def encode(data: bytes, header: bytes, filters: list[dict]) -> bytes:
    return header + lzma.compress(
        data,
        format=lzma.FORMAT_RAW,
        filters=filters,
    )


def mutation_bytes(data: bytes) -> tuple[int, tuple[int, ...], bytes]:
    marker = bytes([len(MAP_KEY)]) + MAP_KEY
    offset = data.find(marker)
    if offset < 0 or data.find(marker, offset + 1) >= 0:
        raise RuntimeError("expected exactly one level_ban map record")
    values_at = offset + len(marker) + 4 + 1
    current = struct.unpack_from("<5Q", data, values_at)
    updated = bytearray(data)
    struct.pack_into("<5Q", updated, values_at, 0, 100, *TRIP_OPTIONS)
    return values_at, current, bytes(updated)


def main() -> None:
    raw = TYPE6.read_bytes()
    data, header, filters = decode(raw)
    values_at, before, changed = mutation_bytes(data)
    if changed == data:
        print(f"level_ban trip options already patched at {values_at:#x}")
        return
    blob = encode(changed, header, filters)
    TYPE6.write_bytes(blob)

    index = json.loads(INDEX.read_text(encoding="utf-8"))
    digest = hashlib.sha1(blob).hexdigest()
    index["types"]["6"]["sha1"] = digest
    index["types"]["6"]["bytes"] = len(blob)
    index["versions"][5] = digest
    INDEX.write_text(
        json.dumps(index, ensure_ascii=False, indent=1) + "\n",
        encoding="utf-8",
    )
    print(f"level_ban options {before} -> {(0, 100, *TRIP_OPTIONS)}")
    print(f"type_6.bin sha1={digest} bytes={len(blob)}")


if __name__ == "__main__":
    main()
