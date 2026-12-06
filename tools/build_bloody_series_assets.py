#!/usr/bin/env python3
"""Build a small launcher delta which aliases the existing Bloody Series hook resources."""
import argparse
import hashlib
import io
import json
from pathlib import Path
import struct
import zipfile

import lz4.block
import UnityPy

from build_bloody_series_data import NAME, SKU, SOURCE

PACKAGE = "package.conf"
RESOURCES = "rf4_x64_Data/resources.assets"
MANAGERS = "rf4_x64_Data/globalgamemanagers"
HOOKS = "rf4_x64_Data/Data/hooks"
PREFAB = f"assets/gfx/hooks/berserk_hooks/clas_20533_20550/{SOURCE}.prefab"
ALIAS = PREFAB.replace(f"/{SOURCE}.prefab", f"/{SKU}.prefab")


def file_hash(path, algorithm):
    with path.open("rb") as fp:
        return hashlib.file_digest(fp, algorithm).hexdigest()


def load_serialized(data):
    return next(iter(UnityPy.load(data).files.values()))


class Delta:
    def __init__(self, source):
        self.file = source.open("rb")
        self.pieces = []
        self.literals = bytearray()

    def add(self, offset, size, literal=False):
        if not size:
            return
        if self.pieces and self.pieces[-1][0] == literal and sum(self.pieces[-1][1:]) == offset:
            self.pieces[-1][2] += size
        else:
            self.pieces.append([int(literal), offset, size])

    def literal(self, data):
        self.add(len(self.literals), len(data), True)
        self.literals.extend(data)

    def changed(self, old, new, origin):
        # Content anchors keep unchanged Unity metadata and localization text local.
        block = 2048
        cursor = 0
        for start in range(0, len(old), block):
            chunk = old[start:start+block]
            found = new.find(chunk, cursor)
            if found < 0:
                continue
            self.literal(new[cursor:found])
            self.add(origin + start, len(chunk))
            cursor = found + len(chunk)
        self.literal(new[cursor:])

    def serialized(self, old_raw, new_raw, origin, changed):
        old, new = load_serialized(old_raw), load_serialized(new_raw)
        starts = sorted(new.objects.values(), key=lambda o: o.byte_start)
        self.changed(old_raw[:old.header.data_offset], new_raw[:starts[0].byte_start], origin)
        for i, obj in enumerate(starts):
            left, right = obj.byte_start, obj.byte_start + obj.byte_size
            previous = old.objects.get(obj.path_id)
            if previous is None:
                if obj.type.name == "Mesh":
                    raise ValueError("The patch must reuse the installed meshes")
                self.literal(new_raw[left:right])
            else:
                old_left = previous.byte_start
                ref = old_raw[old_left:old_left + previous.byte_size]
                if obj.path_id in changed:
                    self.changed(ref, new_raw[left:right], origin + old_left)
                else:
                    if ref != new_raw[left:right]:
                        raise ValueError(f"Unexpected change to Unity object {obj.path_id}")
                    self.add(origin + old_left, len(ref))
            after = starts[i + 1].byte_start if i + 1 < len(starts) else len(new_raw)
            old_after = previous.byte_start + previous.byte_size if previous else 0
            if previous and old_raw[old_after:old_after + after - right] == new_raw[right:after]:
                self.add(origin + old_after, after - right)
            else:
                self.literal(new_raw[right:after])

    def write(self, name, archive):
        before = hashlib.file_digest(self.file, "sha256").hexdigest()
        sha256, sha1 = hashlib.sha256(), hashlib.sha1()
        for literal, offset, size in self.pieces:
            if literal:
                chunk = memoryview(self.literals)[offset:offset+size]
                sha256.update(chunk)
                sha1.update(chunk)
            else:
                self.file.seek(offset)
                remaining = size
                while remaining:
                    chunk = self.file.read(min(remaining, 4 << 20))
                    if not chunk:
                        raise ValueError(f"Truncated source file {name}")
                    sha256.update(chunk)
                    sha1.update(chunk)
                    remaining -= len(chunk)
        self.file.close()
        archive.writestr(name + ".data", self.literals)
        return {"path": name, "before": before, "after": sha256.hexdigest(), "pieces": self.pieces}, sha1.hexdigest()


def unpack_prior(source, prior, asset):
    if file_hash(source, 'sha256') != asset['before']:
        raise ValueError(f"The prior Venga delta expects another baseline for {asset['path']}")
    literals = prior.read(asset['path'] + '.data')
    output = io.BytesIO()
    with source.open('rb') as original:
        for selector, offset, count in asset['pieces']:
            if selector == 0:
                original.seek(offset)
                piece = original.read(count)
            else:
                if selector != 1:
                    raise ValueError('Invalid prior selector')
                piece = literals[offset:offset + count]
            if len(piece) != count:
                raise ValueError('Truncated prior delta data')
            output.write(piece)
    data = output.getvalue()
    if hashlib.sha256(data).hexdigest() != asset['after']:
        raise ValueError(f"The Venga file did not round-trip: {asset['path']}")
    return data



def alias(entries, stock, custom):
    if custom in dict(entries):
        raise ValueError(f"Already registered: {custom}")
    index = next(i for i, (key, _) in enumerate(entries) if key == stock)
    entries.insert(index + 1, (custom, entries[index][1]))


def patch_hooks(source, archive):
    if file_hash(source, "sha1") != "d44af1a244a9b65f897119cbd376f19d44045b5a":
        raise ValueError("The hook bundle differs from the stock client")
    with source.open("rb") as stream:
        head = stream.read(64)
        size, packed, unpacked, flags = struct.unpack_from(">qIII", head, 30)
        directory = bytearray(lz4.block.decompress(stream.read(packed), uncompressed_size=unpacked))
        block_count, block_raw, block_size, block_flags = struct.unpack_from(">IIIH", directory, 16)
        nodes, cab_start, cab_size, cab_flags = struct.unpack_from(">IqqI", directory, 30)
        next_node = directory.index(0, 54) + 1
        stream_start, stream_size, _ = struct.unpack_from(">qqI", directory, next_node)
        start = (stream.tell() + 15) & ~15
        if (flags, block_count, block_raw, block_flags, nodes, cab_start, cab_flags) != (0x243, 1, block_size, 0x40, 2, 0, 4):
            raise ValueError("Unexpected hook bundle layout")
        if start + stream_start + stream_size != size:
            raise ValueError("Unexpected hook bundle stream bounds")
        stream.seek(start)
        original = stream.read(cab_size)
    cab = load_serialized(original)
    bundle = next(o for o in cab.objects.values() if o.type.name == "AssetBundle")
    table = bundle.read_typetree()
    alias(table["m_Container"], PREFAB, ALIAS)
    bundle.save_typetree(table)
    current = cab.save()
    entries = dict(load_serialized(current).objects[bundle.path_id].read_typetree()["m_Container"])
    if entries[PREFAB] != entries[ALIAS]:
        raise ValueError("The new hook must use the same prefab and preload objects")
    pad = (-len(current)) % 16
    total = len(current) + pad + stream_size
    struct.pack_into(">II", directory, 20, total, total)
    struct.pack_into(">q", directory, 42, len(current))
    struct.pack_into(">q", directory, next_node, len(current) + pad)
    packed_dir = lz4.block.compress(directory, store_size=False, mode="high_compression")
    prefix = (64 + len(packed_dir) + 15) & ~15
    updated = bytearray(head)
    struct.pack_into(">qI", updated, 30, prefix + total, len(packed_dir))
    delta = Delta(source)
    delta.literal((updated + packed_dir).ljust(prefix, b"\0"))
    delta.serialized(original, current, start, {bundle.path_id})
    delta.literal(bytes(pad))
    delta.add(start + stream_start, stream_size)
    return delta.write(HOOKS, archive)


def patch_catalog(base, prior, previous, archive):
    resources = load_serialized(unpack_prior(base / RESOURCES, prior, previous[RESOURCES]))
    managers = load_serialized(unpack_prior(base / MANAGERS, prior, previous[MANAGERS]))
    manager = next(o for o in managers.objects.values() if o.type.name == "ResourceManager")
    table = manager.read_typetree()
    entries = table["m_Container"]
    alias(entries, "previews/" + SOURCE, "previews/" + SKU)
    manager.save_typetree(table)
    locales = {ptr["m_PathID"] for key, ptr in entries if key.startswith("itemscatalog/")}
    if len(locales) != 16:
        raise ValueError("Unexpected item localization count")
    for ident in locales:
        asset = resources.objects[ident].parse_as_object()
        items = json.loads(asset.m_Script.lstrip("\ufeff"))["items"]
        if SKU in items or asset.m_Script.count('"items":{') != 1:
            raise ValueError(f"Unexpected locale {ident}")
        entry = {SKU: {**items[SOURCE], "systemId": SKU, "name": NAME}}
        prefix = json.dumps(entry, ensure_ascii=False, separators=(",", ":"))[1:-1]
        asset.m_Script = asset.m_Script.replace('"items":{', '"items":{' + prefix + ",", 1)
        asset.save()
    for name, current, changed in ((RESOURCES, resources, locales), (MANAGERS, managers, {manager.path_id})):
        source = base / name
        delta = Delta(source)
        delta.serialized(source.read_bytes(), current.save(), 0, changed)
        yield delta.write(name, archive)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--client", type=Path, required=True)
    parser.add_argument("--equipment", type=Path, required=True)
    parser.add_argument("--prior", type=Path, required=True, help="Combined Amethyst patch")
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    manifest = Path("cmd/rf4login/equipment_pack.json")
    pack = json.loads(manifest.read_text(encoding="utf-8"))
    with zipfile.ZipFile(args.prior) as prior, zipfile.ZipFile(
            args.output, "x", compression=zipfile.ZIP_DEFLATED, compresslevel=5) as archive:
        previous = {entry["path"]: entry for entry in json.loads(prior.read("manifest.json"))}
        for entry in pack:
            if file_hash(args.equipment / entry["path"], "sha256") != entry["sha256"]:
                raise ValueError(f"Unexpected baseline: {entry['path']}")
        registration = []
        for path, entry in previous.items():
            if path not in (RESOURCES, MANAGERS, PACKAGE):
                archive.writestr(path + ".data", prior.read(path + ".data"))
                registration.append(entry)
        client_config = json.loads(unpack_prior(args.equipment / PACKAGE, prior, previous[PACKAGE]).decode("utf-8-sig"))
        contents = {entry["path"]: entry for entry in client_config["content"]}
        for entry, sha1 in (patch_hooks(args.client / HOOKS, archive), *patch_catalog(args.equipment, prior, previous, archive)):
            contents[entry["path"]].update(size=sum(piece[2] for piece in entry["pieces"]), sha1=sha1)
            registration.append(entry)
        source = args.equipment / PACKAGE
        delta = Delta(source)
        config = json.dumps(client_config, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
        delta.changed(source.read_bytes(), config, 0)
        registration.append(delta.write(PACKAGE, archive)[0])
        archive.writestr("manifest.json", json.dumps(registration, separators=(",", ":")))
    hashes = {entry["path"]: entry["after"] for entry in registration}
    for entry in pack:
        if entry["path"] in hashes:
            entry["amethyst_sha256"] = hashes[entry["path"]]
    args.output.with_name("equipment_pack.json").write_text(json.dumps(pack, indent=2) + "\n", encoding="utf-8")
    print("Registered the stock hook prefab and icon in all 16 locales")


if __name__ == "__main__":
    main()
