#!/usr/bin/env python
"""Add Gift Pond fishing-tour localization to resources.assets.

The patch is idempotent. It updates zh_CN and en_US TextAssets, writes to a
temporary output directory through UnityPy, then verifies the saved asset can
be loaded again before atomically replacing the destination.

Requires UnityPy (tested with 1.25.4).
"""

from __future__ import annotations

import argparse
import gc
import hashlib
import json
import shutil
import tempfile
import time
from pathlib import Path

import UnityPy


PRODUCT_ID = "tour_gift_pond_30"
BRAND_ID = "admin_gift_pond"
LOCALE_PATH_IDS = {"zh_CN": 14112, "en_US": 14113}
DEFAULT_TEXT = {
    "zh_CN": {
        "title": "福袋池塘钓鱼游",
        "description": "30 分钟福袋垂钓之旅，可使用 100000 银币或 5 金币购买机票。",
        "map_name": "福袋池塘",
    },
    "en_US": {
        "title": "Gift Pond Tour",
        "description": (
            "A 30-minute gift-bag fishing trip. "
            "Buy a ticket for 100,000 silver or 5 gold."
        ),
        "map_name": "Gift Pond",
    },
}


def load_text_asset(env: UnityPy.Environment, path_id: int) -> tuple[object, str]:
    obj = next((item for item in env.objects if item.path_id == path_id), None)
    if obj is None:
        raise RuntimeError(f"TextAsset path_id {path_id} not found")
    asset = obj.read(check_read=False)
    script = asset.m_Script
    if not isinstance(script, str):
        script = script.decode("utf-8")
    return asset, script


def patched_script(script: str, locale: str, text: dict[str, str]) -> str:
    data = json.loads(script.lstrip("\ufeff"))
    if data.get("localeId") != locale:
        raise RuntimeError(f"unexpected localeId in {locale}: {data.get('localeId')}")
    items = data.get("items")
    brands = data.get("brands")
    if not isinstance(items, dict) or not isinstance(brands, dict):
        raise RuntimeError(f"{locale} localization schema is missing items/brands")

    items[PRODUCT_ID] = {
        "systemId": PRODUCT_ID,
        "name": text["title"],
        "description": text["description"],
        "hidden": False,
    }
    brands[BRAND_ID] = {
        "itemFamilies": [],
        "systemId": BRAND_ID,
        "name": text["map_name"],
        "description": "",
        "hidden": False,
    }
    map_item = items.get("level_ban")
    if not isinstance(map_item, dict):
        raise RuntimeError(f"{locale} localization is missing level_ban")
    map_item["name"] = text["map_name"]

    return "\ufeff" + json.dumps(data, ensure_ascii=False, separators=(",", ":"))


def apply_patch(assets: Path, texts: dict[str, dict[str, str]], out_dir: Path) -> None:
    env = UnityPy.load(str(assets))
    for locale, path_id in LOCALE_PATH_IDS.items():
        asset, script = load_text_asset(env, path_id)
        asset.m_Script = patched_script(script, locale, texts[locale])
        asset.save()
    env.save(pack="none", out_path=str(out_dir))
    saved = out_dir / assets.name
    if not saved.is_file():
        raise RuntimeError("UnityPy did not write resources.assets")

    verify = UnityPy.load(str(saved))
    for locale, path_id in LOCALE_PATH_IDS.items():
        _, script = load_text_asset(verify, path_id)
        data = json.loads(script.lstrip("\ufeff"))
        item = data["items"].get(PRODUCT_ID)
        brand = data["brands"].get(BRAND_ID)
        if not item or item.get("name") != texts[locale]["title"]:
            raise RuntimeError(f"{locale} product localization verification failed")
        if not brand or brand.get("name") != texts[locale]["map_name"]:
            raise RuntimeError(f"{locale} brand localization verification failed")
    del verify
    del env
    gc.collect()


def replace_with_retry(src: Path, dst: Path) -> None:
    # UnityPy/UnityFS readers may keep a Windows handle alive until GC and
    # antivirus scanners can briefly lock the freshly written asset.
    last: OSError | None = None
    for _ in range(20):
        try:
            src.replace(dst)
            return
        except PermissionError as exc:
            last = exc
            gc.collect()
            time.sleep(0.25)
    raise last or PermissionError(f"could not replace {dst}")


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--assets", required=True, type=Path)
    parser.add_argument("--text-json", type=Path)
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()

    texts = DEFAULT_TEXT
    if args.text_json:
        texts = json.loads(args.text_json.read_text(encoding="utf-8"))
        for locale, defaults in DEFAULT_TEXT.items():
            texts[locale] = {**defaults, **texts.get(locale, {})}

    source = args.assets.resolve()
    if args.check:
        env = UnityPy.load(str(source))
        for locale, path_id in LOCALE_PATH_IDS.items():
            _, script = load_text_asset(env, path_id)
            data = json.loads(script.lstrip("\ufeff"))
            item = data.get("items", {}).get(PRODUCT_ID)
            if not item or item.get("name") != texts[locale]["title"]:
                raise RuntimeError(f"{locale} product localization is missing")
        print(f"{source} localization is patched")
        return

    with tempfile.TemporaryDirectory(prefix="rf4-giftpond-assets-") as tmp:
        out_dir = Path(tmp)
        apply_patch(source, texts, out_dir)
        staged = out_dir / source.name
        digest = hashlib.sha256(staged.read_bytes()).hexdigest()
        backup = source.with_name(source.name + ".before-giftpond-tour")
        if not backup.exists():
            shutil.copy2(source, backup)
        # A rename cannot cross volumes on Windows (temp is commonly on C:
        # while the game lives on D:), so stage the replacement beside the
        # destination before atomically swapping it in.
        local_stage = source.parent / f".{source.name}.giftpond-tour.tmp"
        shutil.copyfile(staged, local_stage)
        replace_with_retry(local_stage, source)
    print(f"{source} updated")
    print(f"sha256={digest} bytes={source.stat().st_size}")
    print(f"backup={backup}")


if __name__ == "__main__":
    main()
