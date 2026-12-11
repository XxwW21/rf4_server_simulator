#!/usr/bin/env python3
"""Build the formal equipment enhancement delta from a signed production client baseline."""

import argparse
import base64
import copy
import hashlib
import json
from pathlib import Path
import struct
import zipfile

import lz4.block

from build_bloody_series_assets import Delta, MANAGERS, RESOURCES, file_hash, load_serialized
from build_journey_data import FAMILIES, PARTS, STONE


# Signature verified with the production Ed25519 component key. The signed package.conf
# also binds unchanged stock bundles that are not separate launcher components.
BASELINE_PAYLOAD_SHA256 = "5eaf2498e91ae5ed9d8263889565d4108a070702b6dae865794c4b1b636c31f0"
DATA = "rf4_x64_Data/"
PROP_BUNDLE = DATA + "Data/props"
BEAD = "crystal_bead_001"
STONE_NAME = "Enhancement Stone"
COMPONENTS = {"GameObject", "Transform", "MeshFilter", "MeshRenderer", "SkinnedMeshRenderer", "MonoBehaviour", "Animation", "TextMesh"}
SHARED = {"Shader", "Texture2D", "Material", "Mesh", "MonoScript", "AnimationClip", "Font"}
JOURNEY_MODELS = {
    "elcon_6003": ("reels_reef", "assets/gfx/reels/reef/elcon_5997_6004"),
    "boatr_10222_SBH80_100": ("rods_wta", "assets/gfx/rods/wta/boatr_10222"),
    "spin_5691": ("reels_beluga", "assets/gfx/reels/beluga/spin_5691"),
    "carp_10140_13_4_50": ("rods_kingfisher", "assets/gfx/rods/kingfisher/carp_10140"),
}
GRADE_SUFFIX = {
    "zh_cn":"强化版", "zh_tw":"強化版", "en_us":"Enhanced", "de_de":"Verstärkt", "es_es":"Mejora",
    "fr_fr":"Amélioration", "id_id":"Peningkatan", "it_it":"Potenziamento", "ja_jp":"強化版",
    "ko_kr":"강화판", "nl_nl":"Versterkt", "pl_pl":"Ulepszenie", "pt_br":"Aprimoramento",
    "ro_ro":"Îmbunătățire", "ru_ru":"Усиление", "tr_tr":"Güçlendirme",
}
STONE_NAMES = {
    "zh_cn": "强化石", "zh_tw": "強化石", "en_us": STONE_NAME, "de_de": "Verstärkungsstein",
    "es_es": "Piedra de mejora", "fr_fr": "Pierre d’amélioration", "id_id": "Batu Peningkatan",
    "it_it": "Pietra di potenziamento", "ja_jp": "強化石", "ko_kr": "강화석", "nl_nl": "Versterkingssteen",
    "pl_pl": "Kamień ulepszenia", "pt_br": "Pedra de aprimoramento", "ro_ro": "Piatră de îmbunătățire",
    "ru_ru": "Камень усиления", "tr_tr": "Güçlendirme Taşı",
}



def clone(obj):
    objects = obj.assets_file.objects
    ident = 900_000_001
    while ident in objects:
        ident += 1
    new = copy.copy(obj)
    new.path_id = ident
    new.set_raw_data(obj.get_raw_data())
    objects[ident] = new
    return new


def remap(node, mapping):
    if isinstance(node, dict):
        if node.get("m_FileID") == 0 and node.get("m_PathID") in mapping:
            node["m_PathID"] = mapping[node["m_PathID"]]
        else:
            for value in node.values():
                remap(value, mapping)
    elif isinstance(node, (list, tuple)):
        for value in node:
            remap(value, mapping)


def add_prefab(cab, table, stock_path, new_path, root_name):
    catalog = dict(table["m_Container"])
    if new_path in catalog:
        raise ValueError(f"Client already contains {new_path}")
    stock = catalog[stock_path]
    start = stock["preloadIndex"]
    deps = copy.deepcopy(table["m_PreloadTable"][start:start + stock["preloadSize"]])
    local_ids = {dep["m_PathID"] for dep in deps if dep["m_FileID"] == 0}
    mapping = {}
    for ident in sorted(local_ids):
        obj = cab.objects[ident]
        if obj.type.name in COMPONENTS:
            mapping[ident] = clone(obj).path_id
        elif obj.type.name not in SHARED:
            raise ValueError(f"Unexpected {stock_path} dependency: {obj.type.name}")
    root = stock["asset"]["m_PathID"]
    for ident, replacement in mapping.items():
        tree = cab.objects[ident].read_typetree()
        remap(tree, mapping)
        if ident == root:
            tree["m_Name"] = root_name
        cab.objects[replacement].save_typetree(tree)
    remap(deps, mapping)
    entry = {"preloadIndex": len(table["m_PreloadTable"]), "preloadSize": len(deps), "asset": {"m_FileID": 0, "m_PathID": mapping[root]}}
    table["m_PreloadTable"].extend(deps)
    table["m_Container"].append((new_path, entry))


def patch_bundle(source, name, stock_path, targets, archive):
    with source.open("rb") as stream:
        head = bytearray(stream.read(64))
        size, packed, unpacked, flags = struct.unpack_from(">qIII", head, 30)
        if head[:12] != b"UnityFS\x00\x00\x00\x00\x08" or flags != 0x243 or size != source.stat().st_size:
            raise ValueError(f"Unrecognized UnityFS layout in {name}")
        directory = bytearray(lz4.block.decompress(stream.read(packed), uncompressed_size=unpacked))
        blocks, raw_size, block_size, block_flags = struct.unpack_from(">IIIH", directory, 16)
        base = (stream.tell() + 15) & ~15
        stream.seek(base)
        if (blocks, raw_size, block_flags) != (1, block_size, 0x40) or raw_size != size - base:
            raise ValueError(f"Expected a single uncompressed data block in {name}")
        count, = struct.unpack_from(">I", directory, 30)
        node, nodes = 34, []
        for _ in range(count):
            offset, length, node_flags = struct.unpack_from(">qqI", directory, node)
            nodes.append((node, offset, length, node_flags))
            node = directory.index(0, node + 20) + 1
        if (len(nodes) < 2 or nodes[0][1] != 0 or nodes[0][3] != 4
                or nodes[1][1] not in (nodes[0][2], (nodes[0][2] + 15) & ~15)):
            raise ValueError(f"Unexpected serialized data boundary in {name}")
        old = stream.read(nodes[0][2])
        if any(stream.read(nodes[1][1] - nodes[0][2])):
            raise ValueError(f"Unexpected serialized data padding in {name}")

    cab = load_serialized(old)
    bundle = next(obj for obj in cab.objects.values() if obj.type.name == "AssetBundle")
    table = bundle.read_typetree()
    for new_path, root_name in targets.items():
        add_prefab(cab, table, stock_path, new_path, root_name)
    table["m_Container"].sort(key=lambda row: row[0])
    bundle.save_typetree(table)
    ident = bundle.path_id
    updated = cab.save()
    verify = load_serialized(updated)
    registry = dict(verify.objects[ident].read_typetree()["m_Container"])
    for path in (stock_path, *targets):
        root = verify.objects[registry[path]["asset"]["m_PathID"]]
        if (root.peek_name().lower() != Path(path).stem or
                path in targets and root.peek_name() != targets[path]):
            raise ValueError(f"Prefab {path} resolves to the wrong root")
    unaligned = nodes[1][1] == nodes[0][2] and nodes[1][1] % 16 != 0
    next_stream = len(updated) if unaligned else (len(updated) + 15) & ~15
    growth = next_stream - nodes[1][1]
    struct.pack_into(">II", directory, 20, raw_size + growth, raw_size + growth)
    struct.pack_into(">q", directory, nodes[0][0] + 8, len(updated))
    for at, offset, _, _ in nodes[1:]:
        struct.pack_into(">q", directory, at, offset + growth)
    packed = lz4.block.compress(directory, store_size=False, mode="high_compression")
    header_size = (64 + len(packed) + 15) & ~15
    struct.pack_into(">qI", head, 30, header_size + raw_size + growth, len(packed))
    delta = Delta(source)
    delta.literal((head + packed).ljust(header_size, b"\x00"))
    delta.serialized(old, updated, base, {ident})
    delta.literal(bytes(next_stream - len(updated)))
    delta.add(base + nodes[1][1], raw_size - nodes[1][1])
    return delta.write(name, archive)


def patch_resources(sources, archive, name_map):
    managers_raw = sources[MANAGERS].read_bytes()
    managers = load_serialized(managers_raw)
    manager = next(obj for obj in managers.objects.values() if obj.type.name == "ResourceManager")
    table = manager.read_typetree()
    registry = dict(table["m_Container"])
    raw = sources[RESOURCES].read_bytes()
    resources = load_serialized(raw)
    changed = set()
    previews = [(BEAD, STONE)] + [(base, f"{base}_plus{n}") for base in FAMILIES for n in range(1, 11)]
    for stock, sku in previews:
        preview = registry["previews/" + stock.lower()]
        key = "previews/" + sku.lower()
        if resources.objects[preview["m_PathID"]].type.name != "Texture2D" or key in registry:
            raise ValueError(f"Invalid stock preview or duplicate enhancement preview: {sku}")
        table["m_Container"].append((key, preview))
    table["m_Container"].sort(key=lambda row: row[0])
    manager.save_typetree(table)
    locales = {k.split("/")[1]: v for k, v in registry.items() if k.startswith("itemscatalog/")}
    if locales.keys() != STONE_NAMES.keys() or locales.keys() != GRADE_SUFFIX.keys():
        raise ValueError("Unexpected localized item catalogs")
    for locale, entry in locales.items():
        resource = resources.objects[entry["m_PathID"]]
        text = resource.parse_as_object()
        script = text.m_Script
        items = json.loads(script.lstrip("\ufeff"))["items"]
        extra = {STONE: {**items[BEAD], "systemId": STONE, "name": STONE_NAMES[locale], "description": ""}}
        for base in (*FAMILIES, *PARTS):
            for n in range(1, 11):
                sku = f"{base}_plus{n}"
                name = f"{items[base]['name']} {GRADE_SUFFIX[locale]} +{n}"
                extra[sku] = {**items[base], "systemId": sku, "name": name}
                if base in FAMILIES and n < 10:
                    key = name.lower()
                    if name_map.setdefault(key, sku) != sku:
                        raise ValueError(f"Ambiguous localized equipment name {name}")
        if any(key in items for key in extra):
            raise ValueError(f"Existing enhancement definition in {locale}")
        contents = json.dumps(extra, ensure_ascii=False, separators=(",", ":"))[1:-1]
        if script.count('"items":{') != 1:
            raise ValueError(f"Unexpected catalog layout in {locale}")
        text.m_Script = script.replace('"items":{', '"items":{' + contents + ",", 1)
        localized = json.loads(text.m_Script.lstrip("\ufeff"))["items"]
        if any(localized[sku] != definition for sku, definition in extra.items()):
            raise ValueError(f"Failed to register enhancement names in {locale}")
        text.save()
        changed.add(resource.path_id)
    results = []
    for name, original, edited, ids in ((RESOURCES, raw, resources, changed),
                                        (MANAGERS, managers_raw, managers, {manager.path_id})):
        delta = Delta(sources[name])
        delta.serialized(original, edited.save(), 0, ids)
        results.append(delta.write(name, archive))
    return results


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--client", required=True, type=Path)
    parser.add_argument("--baseline-manifest", required=True, type=Path)
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--name-map", required=True, type=Path)
    args = parser.parse_args()
    if args.name_map.exists() or args.output.exists():
        raise ValueError("An output already exists")
    envelope = json.loads(args.baseline_manifest.read_bytes())
    signed = base64.b64decode(envelope["payload"], validate=True)
    if hashlib.sha256(signed).hexdigest() != BASELINE_PAYLOAD_SHA256:
        raise ValueError("The signed release payload differs from the verified production baseline")
    components = {c["id"]: c for c in json.loads(signed)["components"]}
    bundles = [(PROP_BUNDLE, f"assets/gfx/beads/crystal_bead/{BEAD}.prefab",
                {f"assets/gfx/craft_materials/{STONE}/{STONE}.prefab": STONE})]
    for sku, (bundle, folder) in JOURNEY_MODELS.items():
        targets = {f"{folder}/{sku.lower()}_plus{n}.prefab": f"{sku}_plus{n}" for n in range(1, 11)}
        bundles.append((DATA + "Data/" + bundle, f"{folder}/{sku.lower()}.prefab", targets))
    paths = [b[0] for b in bundles] + [RESOURCES, MANAGERS, "package.conf"]
    sources = {name: args.client / name for name in paths}
    package = sources["package.conf"]
    raw = package.read_bytes()
    if hashlib.sha256(raw).hexdigest() != components["package.conf"]["sha256"]:
        raise ValueError("package.conf does not match the signed release")
    manifest = json.loads(raw.decode("utf-8-sig"))
    if manifest["version"] != "4.0.25034":
        raise ValueError("Enhancement resources require client 4.0.25034")
    by_name = {e["path"]: e for e in manifest["content"]}
    for name in paths[:-1]:
        if name != PROP_BUNDLE and file_hash(sources[name], "sha256") != components[name]["sha256"]:
            raise ValueError(f"{name} does not match the signed release")
        if file_hash(sources[name], "sha1") != by_name[name]["sha1"]:
            raise ValueError(f"{name} does not match the signed package.conf")
    name_map = {}
    with zipfile.ZipFile(args.output, "x", compression=zipfile.ZIP_DEFLATED, compresslevel=6) as archive:
        entries = [patch_bundle(sources[name], name, stock, targets, archive) for name, stock, targets in bundles]
        entries.extend(patch_resources(sources, archive, name_map))
        for entry, sha1 in entries:
            by_name[entry["path"]].update(size=sum(p[2] for p in entry["pieces"]), sha1=sha1)
        after = json.dumps(manifest, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
        delta = Delta(package)
        delta.changed(raw, after, 0)
        entries.append(delta.write("package.conf", archive))
        archive.writestr("manifest.json", json.dumps([entry for entry, _ in entries], separators=(",", ":")))
    if set(name_map.values()) != {f"{sku}_plus{n}" for sku in FAMILIES for n in range(1, 10)}:
        raise ValueError("Display-name map is missing a grade")
    args.name_map.write_bytes((json.dumps(name_map, ensure_ascii=False, sort_keys=True, indent=1) + "\n").encode())


if __name__ == "__main__":
    main()
