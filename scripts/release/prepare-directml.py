#!/usr/bin/env python3
"""Verify official onnxruntime-directml 1.24.4 wheel, extract DLLs to models/directml/,
and pack internal/neural/embedded/directml.tar.gz for self-contained Windows releases.
"""
import gzip
import hashlib
import io
import os
import sys
import tarfile
import time
import urllib.request
import zipfile

WHEEL_URL = (
    "https://files.pythonhosted.org/packages/be/90/"
    "99566dc6398028e7691a5b12720fd85f757a0901818b84599d28abb3f085/"
    "onnxruntime_directml-1.24.4-cp311-cp311-win_amd64.whl"
)
WHEEL_SHA256 = "96642a787e5a6f33bf043521c0f06eb1eb663f6b830e5862a2026d03f9c90543"

EXPECTED_MEMBERS = {
    "DirectML.dll": (
        "onnxruntime/capi/DirectML.dll",
        "c07cb8c2f870f0152bfb690f64c4b048e78bbc219efad420a9758fc896cbecb0",
    ),
    "onnxruntime.dll": (
        "onnxruntime/capi/onnxruntime.dll",
        "0a49bb13573807ad309aa9967a46471c07d6495bab5b279d1fad474aefd8ef4b",
    ),
    "onnxruntime_providers_shared.dll": (
        "onnxruntime/capi/onnxruntime_providers_shared.dll",
        "85cf8642189d1ff9c4bf3c0bc07dd70ee1555fbb554586a3300c865eff7be811",
    ),
    "LICENSE": (
        "onnxruntime/LICENSE",
        "c250d6278f0b47a6439fb7592b08b58a55eb9f535aa49a1db63211c3f982b674",
    ),
    "ThirdPartyNotices.txt": (
        "onnxruntime/ThirdPartyNotices.txt",
        "fb0af774b4d7cffc5b9d046f2aaeade2f37df2f80abf8033c95dfffcc77a8866",
    ),
}


def sha256_file(path: str) -> str:
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def main() -> int:
    if len(sys.argv) < 2:
        print("usage: prepare-directml.py <wheel_cache_path> [--no-download]", file=sys.stderr)
        return 2
    whl_path = sys.argv[1]
    allow_download = "--no-download" not in sys.argv[2:]

    if not os.path.isfile(whl_path):
        if not allow_download:
            print(f"wheel not found: {whl_path}", file=sys.stderr)
            return 1
        os.makedirs(os.path.dirname(os.path.abspath(whl_path)), exist_ok=True)
        for attempt in range(1, 4):
            try:
                print(f"Downloading {WHEEL_URL} (attempt {attempt}/3) ...")
                urllib.request.urlretrieve(WHEEL_URL, whl_path)
                break
            except Exception as exc:
                if attempt == 3:
                    raise
                print(f"Download attempt {attempt} failed: {exc}; retrying ...", file=sys.stderr)
                time.sleep(2 * attempt)

    got_whl = sha256_file(whl_path)
    if got_whl != WHEEL_SHA256:
        print(f"wheel SHA-256 mismatch: got {got_whl}, want {WHEEL_SHA256}", file=sys.stderr)
        return 1

    os.makedirs("models/directml", exist_ok=True)
    os.makedirs("internal/neural/embedded", exist_ok=True)
    buf = io.BytesIO()
    with zipfile.ZipFile(whl_path) as zf, \
         gzip.GzipFile(filename="", mode="wb", fileobj=buf, compresslevel=9, mtime=0) as gz, \
         tarfile.open(fileobj=gz, mode="w") as tf:
        for name in sorted(EXPECTED_MEMBERS):
            member, want_sha = EXPECTED_MEMBERS[name]
            data = zf.read(member)
            got_sha = hashlib.sha256(data).hexdigest()
            if got_sha != want_sha:
                print(f"{name} SHA-256 mismatch: got {got_sha}, want {want_sha}", file=sys.stderr)
                return 1
            with open(os.path.join("models", "directml", name), "wb") as out:
                out.write(data)
            ti = tarfile.TarInfo(name=f"directml/{name}")
            ti.size = len(data)
            ti.mtime = 0
            ti.mode = 0o644
            tf.addfile(ti, io.BytesIO(data))

    out_gz = os.path.join("internal", "neural", "embedded", "directml.tar.gz")
    with open(out_gz, "wb") as f:
        f.write(buf.getvalue())
    print(f"Prepared DirectML bundle: {out_gz} ({len(buf.getvalue()) / 1048576:.2f} MiB)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
