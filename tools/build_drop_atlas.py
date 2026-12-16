#!/usr/bin/env python3
"""Build compact drop recognition sprite atlas and metadata catalog for MET.

Reads:
1. A deduplicated EternalTree_DropIcons directory (icon_groups.json + icons/*.png)
2. Optionally, the game PC client's StreamingAssets/bundles directory (--bundles)
   to also unpack all Echo (回响, rtcoreicon00 + CoreConfig + CoreDes) icons.

Packs all unique icons into a single RGBA sprite atlas PNG plus a compact
catalog.json under assets/resource/base/drop/.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import math
import os
from pathlib import Path
from PIL import Image

ROOT_DIR = Path(__file__).resolve().parent.parent
DEFAULT_OUT_DIR = ROOT_DIR / "assets" / "resource" / "base" / "drop"

RARITY_MAP = {0: "N", 1: "R", 2: "SR", 3: "SSR", 4: "SP"}


def _read_varint(buf: bytes, pos: int) -> tuple[int, int]:
    val = shift = 0
    while True:
        b = buf[pos]
        pos += 1
        val |= (b & 0x7F) << shift
        if not (b & 0x80):
            return val, pos
        shift += 7


def _parse_proto(buf: bytes) -> list[tuple[int, object]]:
    pos = 0
    out: list[tuple[int, object]] = []
    n = len(buf)
    while pos < n:
        tag, pos = _read_varint(buf, pos)
        fn = tag >> 3
        wt = tag & 7
        if wt == 0:
            v, pos = _read_varint(buf, pos)
            out.append((fn, v))
        elif wt == 2:
            ln, pos = _read_varint(buf, pos)
            out.append((fn, buf[pos : pos + ln]))
            pos += ln
        elif wt == 5:
            out.append((fn, buf[pos : pos + 4]))
            pos += 4
        elif wt == 1:
            out.append((fn, buf[pos : pos + 8]))
            pos += 8
        else:
            break
    return out


def load_echo_entries(bundles_dir: Path, tile_size: int) -> list[tuple[dict, Image.Image]]:
    import UnityPy  # optional: only needed when --bundles is supplied

    manifest_path = bundles_dir / "reflection_manifest.yaml"
    if not manifest_path.exists():
        raise FileNotFoundError(f"reflection_manifest.yaml not found in {bundles_dir}")

    rtcore_bundles: dict[str, str] = {}
    cn_lang_hash = ""
    cn_data_hash = ""
    with manifest_path.open("r", encoding="utf-8") as f:
        for line in f:
            s = line.strip()
            if s.startswith("assets/assetpack/base/filesinglebundle/rtcoreicon00/"):
                k, h = s.split(":", 1)
                cid = os.path.splitext(k.rsplit("/", 1)[-1])[0]
                rtcore_bundles[cid] = h.strip()
            elif s.startswith("assets/assetpack/localization/chinesesimplified/foldersplitbundle/config/language/coredes.bytes:"):
                cn_lang_hash = s.split(":", 1)[1].strip()
            elif s.startswith("assets/assetpack/localization/chinesesimplified/foldersplitbundle/config/jsondata/coreconfig.bytes:"):
                cn_data_hash = s.split(":", 1)[1].strip()

    if not cn_lang_hash or not cn_data_hash:
        raise RuntimeError("Could not locate CoreDes/CoreConfig hashes in reflection_manifest.yaml")

    core_names: dict[int, str] = {}
    env_l = UnityPy.load(str(bundles_dir / cn_lang_hash))
    for o in env_l.objects:
        if o.type.name == "TextAsset":
            d = o.read()
            if getattr(d, "m_Name", "") == "CoreDes":
                raw = d.m_Script.encode("utf-8", "surrogateescape") if isinstance(d.m_Script, str) else bytes(d.m_Script)
                for _, val in _parse_proto(raw):
                    kv = dict(_parse_proto(val))
                    cid = kv.get(1)
                    nm = ""
                    if isinstance(kv.get(2), bytes):
                        for fn, fv in _parse_proto(kv[2]):
                            if fn == 2 and isinstance(fv, bytes):
                                for _, sfv in _parse_proto(fv):
                                    if isinstance(sfv, bytes):
                                        txt = sfv.decode("utf-8", "ignore")
                                        if txt and txt != "ChineseSimplified":
                                            nm = txt
                    if isinstance(cid, int) and nm:
                        core_names[cid] = nm

    core_meta: list[tuple[int, str, str, str]] = []
    env_d = UnityPy.load(str(bundles_dir / cn_data_hash))
    for o in env_d.objects:
        if o.type.name == "TextAsset":
            d = o.read()
            if getattr(d, "m_Name", "") == "CoreConfig":
                raw = d.m_Script.encode("utf-8", "surrogateescape") if isinstance(d.m_Script, str) else bytes(d.m_Script)
                for _, val in _parse_proto(raw):
                    kv = dict(_parse_proto(val))
                    cid = kv.get(1)
                    if not isinstance(cid, int) or cid not in core_names:
                        continue
                    fd: dict[int, object] = {}
                    if isinstance(kv.get(2), bytes):
                        for fn, fv in _parse_proto(kv[2]):
                            if fn not in fd:
                                fd[fn] = fv
                    icon_id = str(fd.get(23, cid))
                    if icon_id not in rtcore_bundles:
                        continue
                    rar_num = fd.get(18, 2)
                    rar_name = RARITY_MAP.get(rar_num if isinstance(rar_num, int) else 2, "SR")
                    core_meta.append((cid, core_names[cid], rar_name, icon_id))

    # Decode & deduplicate by resized tile pixel hash
    seen_hash: dict[str, dict] = {}
    out: list[tuple[dict, Image.Image]] = []
    for cid, name, rar_name, icon_id in sorted(core_meta, key=lambda x: x[0]):
        bpath = bundles_dir / rtcore_bundles[icon_id]
        if not bpath.exists():
            continue
        env = UnityPy.load(str(bpath))
        tile_img: Image.Image | None = None
        for o in env.objects:
            if o.type.name == "Texture2D":
                tile_img = o.read().image.convert("RGBA").resize((tile_size, tile_size), Image.Resampling.LANCZOS)
                break
        if tile_img is None:
            continue
        px_hash = hashlib.sha256(tile_img.tobytes()).hexdigest()[:16]
        eid = f"echo_{cid}"
        if px_hash in seen_hash:
            seen_hash[px_hash].setdefault("aliases", []).append({"id": eid, "name": name})
            continue
        entry = {
            "id": eid,
            "name": f"[回响] {name}",
            "cat": "echo",
            "rar": rar_name,
        }
        seen_hash[px_hash] = entry
        out.append((entry, tile_img))
    return out


def build_atlas(src_dir: Path, out_dir: Path, tile_size: int, bundles_dir: Path | None) -> None:
    groups_path = src_dir / "icon_groups.json"
    if not groups_path.exists():
        raise FileNotFoundError(f"icon_groups.json not found under {src_dir}")

    with groups_path.open("r", encoding="utf-8") as f:
        groups = json.load(f)

    tiles: list[tuple[dict, Image.Image]] = []
    for g in groups:
        icon_rel = g.get("icon_path", "")
        icon_file = src_dir / icon_rel
        if not icon_file.exists():
            continue
        with Image.open(icon_file) as im:
            tile = im.convert("RGBA").resize((tile_size, tile_size), Image.Resampling.LANCZOS)
        aliases = []
        canon_id = str(g["canonical_id"])
        for sub in g.get("items", []):
            sub_id = str(sub.get("id", ""))
            sub_name = str(sub.get("name", ""))
            if sub_id and sub_id != canon_id:
                aliases.append({"id": sub_id, "name": sub_name})
        entry = {
            "id": canon_id,
            "name": str(g.get("canonical_name", "")),
            "cat": str(g.get("category", "")),
            "rar": str(g.get("rarity_name", "")),
        }
        if aliases:
            entry["aliases"] = aliases
        tiles.append((entry, tile))

    echo_count = 0
    if bundles_dir is not None and bundles_dir.exists():
        echo_tiles = load_echo_entries(bundles_dir, tile_size)
        echo_count = len(echo_tiles)
        tiles.extend(echo_tiles)

    count = len(tiles)
    if count == 0:
        raise RuntimeError("No valid icon files found to pack.")

    cols = math.ceil(math.sqrt(count))
    rows = math.ceil(count / cols)
    atlas = Image.new("RGBA", (cols * tile_size, rows * tile_size), (0, 0, 0, 0))

    items = []
    for idx, (entry, tile) in enumerate(tiles):
        col = idx % cols
        row = idx // cols
        atlas.paste(tile, (col * tile_size, row * tile_size))
        entry["col"] = col
        entry["row"] = row
        items.append(entry)

    out_dir.mkdir(parents=True, exist_ok=True)
    atlas_path = out_dir / "icons_atlas.png"
    catalog_path = out_dir / "catalog.json"

    atlas.save(atlas_path, format="PNG", optimize=True, compress_level=9)

    catalog = {
        "schema_version": 1,
        "tile_size": tile_size,
        "cols": cols,
        "rows": rows,
        "count": len(items),
        "items": items,
    }
    with catalog_path.open("w", encoding="utf-8") as f:
        json.dump(catalog, f, ensure_ascii=False, separators=(",", ":"))
        f.write("\n")

    atlas_mb = atlas_path.stat().st_size / (1024 * 1024)
    cat_kb = catalog_path.stat().st_size / 1024
    print(
        f"Built drop atlas: {len(items)} icons (items={len(items)-echo_count}, echoes={echo_count}, {cols}x{rows} @ {tile_size}px)\n"
        f"  {atlas_path}: {atlas_mb:.2f} MB\n"
        f"  {catalog_path}: {cat_kb:.1f} KB"
    )


def main() -> int:
    parser = argparse.ArgumentParser(description="Build MET drop recognition sprite atlas.")
    parser.add_argument(
        "--src",
        type=Path,
        default=Path.home() / "Desktop" / "EternalTree_DropIcons",
        help="Path to unpacked EternalTree_DropIcons directory.",
    )
    parser.add_argument(
        "--bundles",
        type=Path,
        default=None,
        help="Optional path to game StreamingAssets/bundles to also pack Echo (rtcoreicon00) icons.",
    )
    parser.add_argument(
        "--out",
        type=Path,
        default=DEFAULT_OUT_DIR,
        help="Output directory for icons_atlas.png and catalog.json.",
    )
    parser.add_argument(
        "--tile-size",
        type=int,
        default=48,
        help="Tile pixel size in atlas (default: 48).",
    )
    args = parser.parse_args()
    build_atlas(args.src, args.out, args.tile_size, args.bundles)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
