#!/usr/bin/env python3
"""Prepare verified sherpa-onnx Streaming Zipformer Small CTC Chinese ASR voice bundles
for Windows & Android.

Downloads (or uses cached) official k2-fsa/sherpa-onnx release artifacts, verifies
their SHA-256 digests, and produces:
  --windows : internal/voice/embedded/kws_windows.tar.gz
              (sherpa-onnx-c-api.dll + small-ctc-zh-int8 model.int8.onnx + tokens.txt, ~19.5 MiB)
  --android : android/app/libs/sherpa-onnx-classes.jar,
              android/app/src/main/jniLibs/{arm64-v8a,x86_64}/libsherpa-onnx-jni.so,
              android/app/src/main/assets/asr/{model.int8.onnx.gz,tokens.txt,sha256.txt}
  --clean   : reset embedded placeholder to 0 bytes and remove generated Android binary artifacts.
"""

import argparse
import gzip
import hashlib
import io
import os
import shutil
import tarfile
import tempfile
import time
import urllib.request
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]

ARTIFACTS = {
    "asr_model": {
        "filename": "small-ctc-zh-int8.tar.bz2",
        "url": "https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/sherpa-onnx-streaming-zipformer-small-ctc-zh-int8-2025-04-01.tar.bz2",
        "sha256": "b3b309f7ce4a737195fcc6963ea19b0653a7d3401580af5ae0d3e284cbb71f0b",
    },
    "silero_vad": {
        "filename": "silero_vad.int8.onnx",
        "url": "https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/silero_vad.int8.onnx",
        "sha256": "c36d490aff5ab924ca6c7aeec4d8f6bd3d22db6fa17611b9c5b17eae58ac3a20",
    },
    "gtcrn_denoiser": {
        "filename": "gtcrn_simple.onnx",
        "url": "https://github.com/k2-fsa/sherpa-onnx/releases/download/speech-enhancement-models/gtcrn_simple.onnx",
        "sha256": "e77603ac0c23dac3227dd2d7135b3a585cbee2679048aecfa886657d3ae1b534",
    },
    "win_dll": {
        "filename": "win-1.12.32-mt.tar.bz2",
        "url": "https://github.com/k2-fsa/sherpa-onnx/releases/download/v1.12.32/sherpa-onnx-v1.12.32-win-x64-shared-MT-MinSizeRel-lib.tar.bz2",
        "sha256": "015b76b0ef9f83e0736e8a28b24abae740a8708ab27ec991cb04b4aea615549c",
    },
    "android_aar": {
        "filename": "aar-1.12.29.aar",
        "url": "https://github.com/k2-fsa/sherpa-onnx/releases/download/v1.12.29/sherpa-onnx-static-link-onnxruntime-1.12.29.aar",
        "sha256": "b01b05ab9b7f36759bf1906bfac70167d33c56998668e9f7d6fccf86a2022094",
    },
}

ASR_MEMBERS = {
    "model.int8.onnx": "model.int8.onnx",
    "tokens.txt": "tokens.txt",
}


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def download_with_retries(url: str, dst: Path) -> None:
    tmp = dst.with_suffix(dst.suffix + ".tmp")
    req = urllib.request.Request(url, headers={"User-Agent": "naruto-substitute-timer-release/1.0"})
    for attempt in range(1, 4):
        try:
            print(f"Downloading {url} -> {dst} (attempt {attempt}/3)")
            with urllib.request.urlopen(req, timeout=180) as resp, tmp.open("wb") as out:
                shutil.copyfileobj(resp, out, length=1 << 20)
            tmp.replace(dst)
            return
        except Exception as exc:
            tmp.unlink(missing_ok=True)
            if attempt == 3:
                raise
            print(f"Download attempt {attempt} failed: {exc}; retrying...")
            time.sleep(2 * attempt)


def ensure_artifact(key: str, cache_dir: Path, no_download: bool) -> Path:
    meta = ARTIFACTS[key]
    cache_dir.mkdir(parents=True, exist_ok=True)
    dst = cache_dir / meta["filename"]
    if not dst.is_file():
        if no_download:
            raise SystemExit(f"missing cached artifact {dst} (--no-download)")
        download_with_retries(meta["url"], dst)
    got = sha256_file(dst)
    if got != meta["sha256"]:
        raise SystemExit(f"SHA-256 mismatch for {dst}: got {got}, want {meta['sha256']}")
    return dst


def extract_asr_files(asr_tar: Path) -> dict[str, bytes]:
    found: dict[str, bytes] = {}
    with tarfile.open(asr_tar, "r:bz2") as tf:
        for m in tf.getmembers():
            base = os.path.basename(m.name)
            if base in ASR_MEMBERS and m.isfile():
                f = tf.extractfile(m)
                assert f is not None
                found[ASR_MEMBERS[base]] = f.read()
    missing = set(ASR_MEMBERS.values()) - set(found.keys())
    if missing:
        raise SystemExit(f"missing ASR model members: {missing}")
    return found


def prepare_windows(cache_dir: Path, no_download: bool) -> None:
    asr_tar = ensure_artifact("asr_model", cache_dir, no_download)
    vad_path = ensure_artifact("silero_vad", cache_dir, no_download)
    gtcrn_path = ensure_artifact("gtcrn_denoiser", cache_dir, no_download)
    win_tar = ensure_artifact("win_dll", cache_dir, no_download)
    model_files = extract_asr_files(asr_tar)
    vad_bytes = vad_path.read_bytes()
    gtcrn_bytes = gtcrn_path.read_bytes()

    dll_bytes = None
    with tarfile.open(win_tar, "r:bz2") as tf:
        for m in tf.getmembers():
            if os.path.basename(m.name) == "sherpa-onnx-c-api.dll" and m.isfile():
                f = tf.extractfile(m)
                assert f is not None
                dll_bytes = f.read()
                break
    if not dll_bytes:
        raise SystemExit("sherpa-onnx-c-api.dll not found in archive")

    out_path = ROOT / "internal" / "voice" / "embedded" / "kws_windows.tar.gz"
    out_path.parent.mkdir(parents=True, exist_ok=True)
    buf = io.BytesIO()
    with gzip.GzipFile(filename="", mode="wb", fileobj=buf, compresslevel=9, mtime=0) as gz, \
         tarfile.open(fileobj=gz, mode="w") as out:
        all_items = {
            "sherpa-onnx-c-api.dll": dll_bytes,
            "silero_vad.int8.onnx": vad_bytes,
            "gtcrn_simple.onnx": gtcrn_bytes,
            **model_files,
        }
        for name in sorted(all_items):
            data = all_items[name]
            ti = tarfile.TarInfo(name=name)
            ti.size = len(data)
            ti.mode = 0o644
            ti.mtime = 0
            out.addfile(ti, io.BytesIO(data))
    out_path.write_bytes(buf.getvalue())
    print(f"Prepared Windows streaming ASR + Silero VAD + GTCRN bundle: {out_path.relative_to(ROOT)} ({out_path.stat().st_size / 1048576:.2f} MiB)")


def prepare_android(cache_dir: Path, no_download: bool) -> None:
    asr_tar = ensure_artifact("asr_model", cache_dir, no_download)
    vad_path = ensure_artifact("silero_vad", cache_dir, no_download)
    gtcrn_path = ensure_artifact("gtcrn_denoiser", cache_dir, no_download)
    aar_path = ensure_artifact("android_aar", cache_dir, no_download)
    model_files = extract_asr_files(asr_tar)

    libs_dir = ROOT / "android" / "app" / "libs"
    jni_dir = ROOT / "android" / "app" / "src" / "main" / "jniLibs"
    assets_dir = ROOT / "android" / "app" / "src" / "main" / "assets" / "asr"
    old_kws_dir = ROOT / "android" / "app" / "src" / "main" / "assets" / "kws"
    if old_kws_dir.is_dir():
        shutil.rmtree(old_kws_dir)
    libs_dir.mkdir(parents=True, exist_ok=True)
    assets_dir.mkdir(parents=True, exist_ok=True)

    with zipfile.ZipFile(aar_path, "r") as zf:
        (libs_dir / "sherpa-onnx-classes.jar").write_bytes(zf.read("classes.jar"))
        for abi in ("arm64-v8a", "x86_64"):
            abi_dir = jni_dir / abi
            abi_dir.mkdir(parents=True, exist_ok=True)
            so_member = f"jni/{abi}/libsherpa-onnx-jni.so"
            (abi_dir / "libsherpa-onnx-jni.so").write_bytes(zf.read(so_member))

    model_raw = model_files["model.int8.onnx"]
    model_sha = hashlib.sha256(model_raw).hexdigest()[:16]
    gz_buf = io.BytesIO()
    with gzip.GzipFile(fileobj=gz_buf, mode="wb", compresslevel=9, mtime=0) as gf:
        gf.write(model_raw)
    (assets_dir / "model.int8.dat").write_bytes(gz_buf.getvalue())
    (assets_dir / "tokens.txt").write_bytes(model_files["tokens.txt"])
    (assets_dir / "silero_vad.int8.onnx").write_bytes(vad_path.read_bytes())
    (assets_dir / "gtcrn_simple.onnx").write_bytes(gtcrn_path.read_bytes())
    (assets_dir / "sha256.txt").write_text(model_sha + "\n", encoding="utf-8")

    print(
        f"Prepared Android streaming ASR + Silero VAD + GTCRN runtime under android/app/ "
        f"(model.int8.dat={len(gz_buf.getvalue()) / 1048576:.2f} MiB, vad=0.20 MiB, gtcrn=0.51 MiB, sha={model_sha})"
    )


def clean() -> None:
    win_bundle = ROOT / "internal" / "voice" / "embedded" / "kws_windows.tar.gz"
    win_bundle.parent.mkdir(parents=True, exist_ok=True)
    win_bundle.write_bytes(b"")
    for p in [
        ROOT / "android" / "app" / "libs" / "sherpa-onnx-classes.jar",
        ROOT / "android" / "app" / "src" / "main" / "jniLibs",
        ROOT / "android" / "app" / "src" / "main" / "assets" / "kws",
        ROOT / "android" / "app" / "src" / "main" / "assets" / "asr",
    ]:
        if p.is_dir():
            shutil.rmtree(p)
        elif p.is_file():
            p.unlink()
    print("Cleaned generated voice binary artifacts.")


def default_cache_dir() -> str:
    local_cache = Path("/hdd/naruto-ai/tmp/sherpa")
    if local_cache.is_dir():
        return str(local_cache)
    return str(Path(tempfile.gettempdir()) / "naruto-sherpa-cache")


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--cache-dir", default=default_cache_dir())
    ap.add_argument("--no-download", action="store_true")
    ap.add_argument("--windows", action="store_true")
    ap.add_argument("--android", action="store_true")
    ap.add_argument("--clean", action="store_true")
    args = ap.parse_args()

    if args.clean:
        clean()
        return
    if not args.windows and not args.android:
        args.windows = True
        args.android = True
    cache_dir = Path(args.cache_dir)
    if args.windows:
        prepare_windows(cache_dir, args.no_download)
    if args.android:
        prepare_android(cache_dir, args.no_download)


if __name__ == "__main__":
    main()
