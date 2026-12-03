#!/usr/bin/env python3
"""生成可发布的官网目录：python3 website/build.py <输出目录>

版本号、下载地址、体积和 SHA-256 取自国内镜像的 latest.json，
所以官网展示的版本始终是镜像上真正能下载到的版本。
镜像暂时不可用时，保留 index.html 里写好的版本。
"""
import json
import re
import shutil
import sys
import urllib.request
from pathlib import Path

MIRROR = "https://download.imfourj.cn/jvideo"
SRC = Path(__file__).resolve().parent


def fetch(url):
    req = urllib.request.Request(url, headers={"User-Agent": "website-build"})
    with urllib.request.urlopen(req, timeout=20) as r:
        return r.read().decode("utf-8")


def stamp(html, latest, sums):
    version = latest["tag_name"].removeprefix("v")
    if not re.fullmatch(r"\d+\.\d+\.\d+", version):
        raise ValueError(f"unexpected version {version!r}")
    name = f"jvideo-setup-{version}-amd64.exe"
    asset = next(a for a in latest["assets"] if a["name"] == name)
    sha = next(l.split()[0] for l in sums.splitlines() if l.split()[1:] == [name])
    if not re.fullmatch(r"[0-9a-f]{64}", sha):
        raise ValueError("unexpected SHA-256")
    old = re.search(r'data-version="([^"]+)"', html)[1]
    html = html.replace(f"/v{old}/jvideo-setup-{old}-", f"/v{version}/jvideo-setup-{version}-")
    html = html.replace(f'data-version="{old}"', f'data-version="{version}"')
    html = html.replace(f"<span data-ver>{old}<", f"<span data-ver>{version}<")
    size = f"{round(asset['size'] / 1e6)} MB"
    html = re.sub(r"(data-size>)[^<]+", rf"\g<1>{size}", html)
    html = re.sub(r"(data-sha>)[^<]+", rf"\g<1>{sha}", html)
    return html, version


def main():
    out = Path(sys.argv[1])
    shutil.copytree(SRC, out, dirs_exist_ok=True, ignore=shutil.ignore_patterns("*.py", "*.md", "__pycache__"))
    page = out / "index.html"
    try:
        latest = json.loads(fetch(f"{MIRROR}/latest.json"))
        sums = fetch(f"{MIRROR}/releases/{latest['tag_name']}/SHA256SUMS.txt")
        html, version = stamp(page.read_text("utf-8"), latest, sums)
        page.write_text(html, "utf-8")
        print(f"stamped {version}")
    except Exception as e:  # noqa: BLE001  镜像异常不应阻断发布
        print(f"::warning::镜像版本信息不可用，保留页面内版本：{e}")


if __name__ == "__main__":
    main()
