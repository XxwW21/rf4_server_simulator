"""Build scene updates that reuse the Norwegian Sea ATM's native Standard shader."""
import argparse
import hashlib
import json
from pathlib import Path
import zipfile

import UnityPy

SCENE = "rf4_x64_Data/level24"
STOCK = "ea5ea413de5e4394befcaece823d665dead3ea640a7d2c6867865c9ad1bf7203"
ORIGINAL_PROP = "8f48eeb6c6b41d148cd04c03c1fd067cfc4b6d72dbf3c77a08212b2b4f715f1e"
STOCK_SHADER = 13836
STOCK_SHADER_HASH = "96a6c05857e5a8946a10214fe82f81aefe6ed1fb408fa0353c40ce028a65b9d6"


def sha(data):
    return hashlib.sha256(data).hexdigest()


def load(source):
    return next(iter(UnityPy.load(source).files.values()))


def original_prop(stock, archive_path):
    with zipfile.ZipFile(archive_path) as archive:
        asset, = json.loads(archive.read("manifest.json"))
        if (asset["path"], asset["before"], asset["after"]) != (SCENE, STOCK, ORIGINAL_PROP):
            raise ValueError("Expected the original Lucky Junction patch")
        sources = (stock, archive.read(SCENE + ".data"))
        return b"".join(sources[source][offset:offset+count] for source, offset, count in asset["pieces"])


def repair(stock, previous, data_path):
    original = load(stock)
    scene = load(previous)
    resources = load(str(data_path / "resources.assets"))
    shader = resources.objects[STOCK_SHADER]
    if shader.type.name != "Shader" or sha(shader.get_raw_data()) != STOCK_SHADER_HASH:
        raise ValueError("The client is missing the expected Windows Standard shader")
    atm = load(str(data_path / "sharedassets15.assets")).objects[35].read()
    if (atm.m_Name, atm.m_Shader.m_PathID) != ("bankomat_02_mat", STOCK_SHADER):
        raise ValueError("The client ATM uses an unexpected material")
    resources_id = next(i for i, external in enumerate(scene.externals, 1) if external.path == "resources.assets")
    new_ids = set(scene.objects).difference(original.objects)
    targets = [scene.objects[i] for i in sorted(new_ids) if scene.objects[i].type.name == "Material"]
    standalone_shaders = [i for i in new_ids if scene.objects[i].type.name == "Shader"]
    if len(targets) != 20 or len(standalone_shaders) != 1:
        raise ValueError("The original prop material layout is different")
    for material in targets:
        tree = material.read_typetree()
        if tree["m_Shader"] != {"m_FileID": 0, "m_PathID": standalone_shaders[0]}:
            raise ValueError(f"Unexpected shader in {tree['m_Name']}")
        tree["m_Shader"] = {"m_FileID": resources_id, "m_PathID": STOCK_SHADER}
        material.save_typetree(tree)
    del scene.objects[standalone_shaders[0]]
    fixed = scene.save()
    checked = load(fixed)
    material_ids = {material.path_id for material in targets}
    for obj_id, obj in checked.objects.items():
        if obj_id in material_ids:
            tree = obj.read_typetree()
            expected = scene.objects[obj_id].read_typetree()
            if tree["m_Shader"] != {"m_FileID": resources_id, "m_PathID": STOCK_SHADER}:
                raise ValueError(f"Failed to rebind material {obj_id}")
            if tree["m_SavedProperties"] != expected["m_SavedProperties"]:
                raise ValueError(f"Material properties changed for {obj_id}")
        elif obj.get_raw_data() != scene.objects[obj_id].get_raw_data():
            raise ValueError(f"Unexpected scene object change {obj_id}")
    return fixed


def delta(source, target, literals):
    pieces = []

    def add(selector, offset, count):
        if not count:
            return
        if pieces and pieces[-1][0] == selector and sum(pieces[-1][1:]) == offset:
            pieces[-1][2] += count
        else:
            pieces.append([selector, offset, count])

    def add_literal(data):
        add(1, len(literals), len(data))
        literals.extend(data)

    cursor = 0
    for offset in range(0, len(source), 2048):
        anchor = source[offset:offset+2048]
        found = target.find(anchor, cursor)
        if found < 0:
            continue
        add_literal(target[cursor:found])
        add(0, offset, len(anchor))
        cursor = found + len(anchor)
    add_literal(target[cursor:])
    return {"before": sha(source), "pieces": pieces}


def write_patch(path, primary, target, alternate):
    literals = bytearray()
    entry = {"path": SCENE, "after": sha(target), **delta(primary, target, literals)}
    entry["alternatives"] = [delta(alternate, target, literals)]
    for before, pieces in ((primary, entry["pieces"]), (alternate, entry["alternatives"][0]["pieces"])):
        if b"".join((before, literals)[source][offset:offset+count] for source, offset, count in pieces) != target:
            raise ValueError("Generated delta does not reproduce the scene")
    with zipfile.ZipFile(path, "w", compression=zipfile.ZIP_DEFLATED, compresslevel=7) as archive:
        archive.writestr(SCENE + ".data", literals)
        archive.writestr("manifest.json", json.dumps([entry], separators=(",", ":")))
    if path.stat().st_size > 4 << 20:
        raise ValueError("Scene patch exceeds the component download limit")


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--client-data", type=Path, required=True)
    cli.add_argument("--previous", type=Path, required=True)
    cli.add_argument("--stage", type=Path, required=True)
    args = cli.parse_args()
    stock = (args.client_data / "level24").read_bytes()
    if sha(stock) != STOCK:
        raise ValueError("Use an unmodified 4.0.25034 level24")
    previous = original_prop(stock, args.previous)
    if sha(previous) != ORIGINAL_PROP:
        raise ValueError("Original scene delta has the wrong output digest")
    fixed = repair(stock, previous, args.client_data)
    args.stage.mkdir(parents=True, exist_ok=True)
    write_patch(args.stage / "lucky_junction.zip", previous, fixed, stock)
    write_patch(args.stage / "rollback-lucky_junction.zip", fixed, stock, previous)
    (args.stage / "level24.fixed").write_bytes(fixed)
    print("20 materials now use the same native Standard shader as bankomat_02_mat")
    print("Patched scene:", sha(fixed))


if __name__ == "__main__":
    main()
