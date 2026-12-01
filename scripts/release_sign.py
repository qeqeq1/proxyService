#!/usr/bin/env python3
"""给 release 产物签名并生成 update-manifest.json，或回验签名。

用法：
    python3 scripts/release_sign.py sign   --dist dist --key signing.pem --version v0.4.0
    python3 scripts/release_sign.py verify --dist dist --public public.pem

私钥只在本进程读取，不写入 dist，也不打印到标准输出。
"""
import argparse
import base64
import hashlib
import json
import os
import subprocess
import sys

MANIFEST = "update-manifest.json"


def list_targets(dist):
    for name in sorted(os.listdir(dist)):
        path = os.path.join(dist, name)
        if name == MANIFEST or not os.path.isfile(path):
            continue
        yield name, path


def sign(dist, key_path, version):
    if not os.path.exists(key_path):
        raise SystemExit(f"私钥不存在: {key_path}")

    assets = []
    for name, path in list_targets(dist):
        data = open(path, "rb").read()
        digest = hashlib.sha256(data).hexdigest()
        result = subprocess.run(
            ["openssl", "pkeyutl", "-sign", "-inkey", key_path, "-rawin", "-in", path],
            capture_output=True,
        )
        if result.returncode != 0:
            raise SystemExit(f"签名失败 {name}: {result.stderr.decode()}")
        signature = result.stdout
        assets.append({
            "name": name,
            "sha256": digest,
            "signature": base64.b64encode(signature).decode(),
        })
        print(f"已签名 {name} sha256={digest[:12]} 签名长度={len(signature)}")

    if not assets:
        raise SystemExit("dist 里没有可签名的产物")

    manifest = {"version": version, "assets": assets}
    with open(os.path.join(dist, MANIFEST), "w", encoding="utf-8") as handle:
        json.dump(manifest, handle, ensure_ascii=False, indent=2)
    print(f"已生成 {MANIFEST}，共 {len(assets)} 个产物")


def verify(dist, public_path):
    manifest_path = os.path.join(dist, MANIFEST)
    if not os.path.exists(manifest_path):
        raise SystemExit(f"找不到 {manifest_path}")

    manifest = json.load(open(manifest_path, encoding="utf-8"))
    failures = 0
    for item in manifest.get("assets", []):
        name = item["name"]
        binary = os.path.join(dist, name)
        if not os.path.exists(binary):
            print(f"缺失产物 {name}", file=sys.stderr)
            failures += 1
            continue

        digest = hashlib.sha256(open(binary, "rb").read()).hexdigest()
        if digest != item["sha256"]:
            print(f"摘要不一致 {name}", file=sys.stderr)
            failures += 1
            continue

        sig_path = binary + ".sig"
        with open(sig_path, "wb") as handle:
            handle.write(base64.b64decode(item["signature"]))
        result = subprocess.run(
            ["openssl", "pkeyutl", "-verify", "-pubin", "-inkey", public_path,
             "-rawin", "-in", binary, "-sigfile", sig_path],
            capture_output=True,
        )
        os.remove(sig_path)
        if result.returncode != 0:
            print(f"验签失败 {name}: {result.stdout.decode()} {result.stderr.decode()}",
                  file=sys.stderr)
            failures += 1
            continue
        print(f"验签通过 {name}")

    if failures:
        raise SystemExit(f"{failures} 个产物校验失败")
    print(f"全部 {len(manifest.get('assets', []))} 个产物校验通过")


def main():
    parser = argparse.ArgumentParser()
    sub = parser.add_subparsers(dest="action", required=True)

    sign_parser = sub.add_parser("sign")
    sign_parser.add_argument("--dist", default="dist")
    sign_parser.add_argument("--key", required=True)
    sign_parser.add_argument("--version", required=True)

    verify_parser = sub.add_parser("verify")
    verify_parser.add_argument("--dist", default="dist")
    verify_parser.add_argument("--public", required=True)

    args = parser.parse_args()
    if args.action == "sign":
        sign(args.dist, args.key, args.version)
    else:
        verify(args.dist, args.public)


if __name__ == "__main__":
    main()
