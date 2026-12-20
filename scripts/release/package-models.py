#!/usr/bin/env python3
"""Deterministically package desktop (ONNX) and mobile (NTM1) HUD AI model
archives, model-manifest.json, and SHA256SUMS.txt for independent model releases.
"""
import argparse
import gzip
import hashlib
import io
import json
import os
import re
import sys
import tarfile
from datetime import datetime, timezone

MODEL_VERSION_RE = re.compile(r"^m\d{4}\.\d{2}\.\d{2}(\.[1-9]\d*)?$")

DESKTOP_FILES = [
    ("m0_scene/hud_scene_classes.json", "m0_scene/hud_scene_classes.json"),
    ("m0_scene/hud_scene_int8.onnx", "m0_scene/hud_scene_int8.onnx"),
    ("m0_scene/hud_scene_fp32.onnx", "m0_scene/hud_scene_fp32.onnx"),
    ("m1_beads/hud_beads_int8.onnx", "m1_beads/hud_beads_int8.onnx"),
    ("m1_beads/hud_beads_fp32.onnx", "m1_beads/hud_beads_fp32.onnx"),
    ("m3_avatar/avatar_emb_int8.onnx", "m3_avatar/avatar_emb_int8.onnx"),
    ("m3_avatar/avatar_gallery_128d.bin", "m3_avatar/avatar_gallery_128d.bin"),
    ("m3_avatar/avatar_gallery_128d.json", "m3_avatar/avatar_gallery_128d.json"),
]

MOBILE_FILES = [
    ("mobile/hud_scene_classes.json", "hud_scene_classes.json"),
    ("mobile/m0_scene.ntm", "m0_scene.ntm"),
    ("mobile/m1_beads.ntm", "m1_beads.ntm"),
    ("mobile/m3_avatar.ntm", "m3_avatar.ntm"),
    ("mobile/avatar_gallery_128d_fp16.bin", "avatar_gallery_128d_fp16.bin"),
    ("mobile/avatar_gallery_128d.json", "avatar_gallery_128d.json"),
]


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def build_tar_gz(entries: list[tuple[str, bytes]]) -> bytes:
    buf = io.BytesIO()
    with gzip.GzipFile(filename="", mode="wb", fileobj=buf, compresslevel=9, mtime=0) as gz:
        with tarfile.open(fileobj=gz, mode="w", format=tarfile.USTAR_FORMAT) as tf:
            for arcname, data in sorted(entries, key=lambda x: x[0]):
                ti = tarfile.TarInfo(name=arcname)
                ti.size = len(data)
                ti.mtime = 0
                ti.mode = 0o644
                ti.uid = 0
                ti.gid = 0
                ti.uname = ""
                ti.gname = ""
                tf.addfile(ti, io.BytesIO(data))
    return buf.getvalue()


def load_files(models_dir: str, spec: list[tuple[str, str]]) -> list[tuple[str, bytes]]:
    out = []
    for src_rel, arc_name in spec:
        full = os.path.join(models_dir, src_rel)
        if not os.path.isfile(full):
            raise FileNotFoundError(f"missing required model file: {full}")
        with open(full, "rb") as f:
            data = f.read()
        if not data:
            raise ValueError(f"empty model file: {full}")
        out.append((arc_name, data))
    return out


def main() -> int:
    ap = argparse.ArgumentParser(description="Package independent HUD AI model release archives.")
    ap.add_argument("--version", required=True, help="Model release version tag, e.g. m2026.12.18")
    ap.add_argument("--models-dir", default="models", help="Source models directory")
    ap.add_argument("--out-dir", required=True, help="Output directory for release assets")
    ap.add_argument("--min-app-version", default="0.4.0", help="Minimum compatible app version")
    ap.add_argument("--summary", default="", help="Short release summary stored in manifest")
    ap.add_argument("--published-at", default="", help="ISO-8601 UTC timestamp (default: now)")
    ap.add_argument("--update-embedded", default="", help="Optional path to refresh embedded models.tar.gz")
    args = ap.parse_args()

    if not MODEL_VERSION_RE.match(args.version):
        print(f"invalid model version {args.version!r}: expected mYYYY.MM.DD or mYYYY.MM.DD.N", file=sys.stderr)
        return 2

    desktop_entries = load_files(args.models_dir, DESKTOP_FILES)
    mobile_entries = load_files(args.models_dir, MOBILE_FILES)

    gal_meta = json.loads(dict(desktop_entries)["m3_avatar/avatar_gallery_128d.json"].decode("utf-8"))
    scene_meta = json.loads(dict(desktop_entries)["m0_scene/hud_scene_classes.json"].decode("utf-8"))

    published_at = args.published_at or datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    summary = args.summary.strip() or (
        f"端侧 HUD AI 模型包 {args.version}（M0 {len(scene_meta.get('classes', []))} 类场景门控 + "
        f"M1 192×64 替身豆与能量条 + M3 {gal_meta.get('count', 0)} 位忍者 128D 特征库）"
    )

    inner_meta = {
        "schema_version": 1,
        "license": "LicenseRef-MITNC-1.0",
        "model_version": args.version,
        "published_at": published_at,
        "min_app_version": args.min_app_version,
        "desktop_format": "onnx-v1",
        "mobile_format": "ntm1",
        "summary": summary,
        "components": {
            "m0_scene": {
                "version": "v2",
                "input": [1, 3, 96, 160],
                "classes": len(scene_meta.get("classes", [])),
            },
            "m1_beads": {
                "version": "v3",
                "input": [1, 3, 64, 192],
                "slots": 6,
            },
            "m3_avatar": {
                "version": "v2",
                "input": [1, 3, 64, 64],
                "dim": int(gal_meta.get("dim", 128)),
                "ninjas": int(gal_meta.get("count", 0)),
            },
        },
    }
    inner_meta_bytes = (json.dumps(inner_meta, ensure_ascii=False, indent=2) + "\n").encode("utf-8")

    extra_entries = [("model-manifest.json", inner_meta_bytes)]
    lic_path = os.path.join(os.path.dirname(os.path.abspath(args.models_dir)), "LICENSE")
    if os.path.isfile(lic_path):
        with open(lic_path, "rb") as lf:
            extra_entries.append(("LICENSE", lf.read()))
    desktop_gz = build_tar_gz(desktop_entries + extra_entries)
    mobile_gz = build_tar_gz(mobile_entries + extra_entries)

    manifest = dict(inner_meta)
    manifest["packages"] = {
        "desktop": {
            "file": "naruto-models-desktop.tar.gz",
            "size": len(desktop_gz),
            "sha256": sha256_bytes(desktop_gz),
        },
        "mobile": {
            "file": "naruto-models-mobile.tar.gz",
            "size": len(mobile_gz),
            "sha256": sha256_bytes(mobile_gz),
        },
    }
    manifest_bytes = (json.dumps(manifest, ensure_ascii=False, indent=2) + "\n").encode("utf-8")

    os.makedirs(args.out_dir, exist_ok=True)
    artifacts = {
        "model-manifest.json": manifest_bytes,
        "naruto-models-desktop.tar.gz": desktop_gz,
        "naruto-models-mobile.tar.gz": mobile_gz,
    }
    for name, data in artifacts.items():
        with open(os.path.join(args.out_dir, name), "wb") as f:
            f.write(data)

    sums_lines = [f"{sha256_bytes(artifacts[name])}  {name}\n" for name in sorted(artifacts)]
    with open(os.path.join(args.out_dir, "SHA256SUMS.txt"), "wb") as f:
        f.write("".join(sums_lines).encode("utf-8"))

    if args.update_embedded:
        os.makedirs(os.path.dirname(os.path.abspath(args.update_embedded)), exist_ok=True)
        with open(args.update_embedded, "wb") as f:
            f.write(desktop_gz)
        print(f"Updated embedded desktop models: {args.update_embedded} ({len(desktop_gz):,} B)")

    print(
        f"Packaged model release {args.version} in {args.out_dir}: "
        f"desktop={len(desktop_gz)/1048576:.2f} MiB, mobile={len(mobile_gz)/1048576:.2f} MiB"
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
