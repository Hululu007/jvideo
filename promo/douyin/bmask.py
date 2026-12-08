"""B 版脱敏：把真实界面截图里的平台名换成品类名，平台图标换成通用图标。

截图和文字坐标由 internal/app/promo_shot_test.go 生成（JV_PROMO_SHOT=dir）：
每张 name.png 旁边有 name.json，记录每段文字在窗口里的位置（DIP，截图是 2 倍）。
"""
from __future__ import annotations

import json
import re
from pathlib import Path

from PIL import Image, ImageDraw, ImageFont

SCALE = 2

# 平台名 → 品类名（尽量不比原文长，免得挤到旁边）
REPL = [
    ("红果短剧", "短剧"), ("哔哩哔哩", "番剧"), ("网易云音乐", "音乐"),
    ("抖音", "视频"), ("红果", "短剧"), ("B站", "番剧"), ("网易云", "音乐"),
]
PAT = re.compile("|".join(re.escape(a) for a, _ in REPL))
# 只是无障碍标签、画面上没有这段字的
SKIP = re.compile(r"^(@|启用|打开|切换到|关闭|停用)")
EXACT_ICON = {"抖音", "红果短剧", "哔哩哔哩", "网易云音乐"}
CAT_COLOR = {"视频": (232, 163, 61), "短剧": (58, 165, 143), "番剧": (98, 112, 255), "音乐": (170, 104, 242)}


def replace_names(s: str) -> str:
    return PAT.sub(lambda m: dict(REPL)[m.group(0)], s)


def _lum(c):
    return 0.299 * c[0] + 0.587 * c[1] + 0.114 * c[2]


def _median(cols):
    if not cols:
        return (0, 0, 0)
    return tuple(sorted(c[i] for c in cols)[len(cols) // 2] for i in range(3))


def _bg_of(im, x0, y0, x1, y1):
    px = im.load()
    W, H = im.size
    ring = []
    for x in range(max(0, x0 - 2), min(W, x1 + 2)):
        for y in (max(0, y0 - 2), min(H - 1, y1 + 1)):
            ring.append(px[x, y][:3])
    for y in range(max(0, y0), min(H, y1)):
        for x in (max(0, x0 - 2), min(W - 1, x1 + 1)):
            ring.append(px[x, y][:3])
    return _median(ring)


def _ink_bbox(im, x0, y0, x1, y1, bg, thr=55):
    px = im.load()
    xs, ys, ink = [], [], []
    bl = _lum(bg)
    for y in range(y0, y1):
        for x in range(x0, x1):
            c = px[x, y][:3]
            if abs(_lum(c) - bl) > thr:
                xs.append(x)
                ys.append(y)
                ink.append(c)
    if not xs:
        return None, None
    # 文字颜色：离背景最远的那批像素
    ink.sort(key=lambda c: -abs(_lum(c) - bl))
    return (min(xs), min(ys), max(xs) + 1, max(ys) + 1), _median(ink[: max(1, len(ink) // 3)])


def _saturated_bbox(im, x0, y0, x1, y1):
    px = im.load()
    xs, ys = [], []
    for y in range(y0, y1):
        for x in range(x0, x1):
            r, g, b = px[x, y][:3]
            if max(r, g, b) - min(r, g, b) > 60:
                xs.append(x)
                ys.append(y)
    if len(xs) < 20:
        return None
    return min(xs), min(ys), max(xs) + 1, max(ys) + 1


MODULE_DESC = {"推荐/精选": "抖音", "免登录看": "红果短剧", "首页动态": "哔哩哔哩", "发现歌单": "网易云音乐"}


def _module_rows(boxes):
    """功能模块页：平台名和侧栏重名，坐标查不到，用正下方那行描述推出来。"""
    out = []
    for b in boxes:
        for k, name in MODULE_DESC.items():
            if b["Text"].startswith(k) and b["X"] > 400:
                out.append({"Text": name, "X": b["X"], "Y": b["Y"] - 19, "W": len(name) * 15.5 + 2, "H": 17, "module": True})
    return out


def mask_shot(png: Path, font_path: Path, out: Path):
    im = Image.open(png).convert("RGB")
    boxes = json.loads(Path(png.with_suffix(".json")).read_text() or "[]") or []
    boxes += _module_rows(boxes)
    if png.stem.startswith("ne-lyrics"):  # 歌词页盖住了下面的发现页，只剩底部播放栏可见
        boxes = [b for b in boxes if b["Y"] >= 720]
    d = ImageDraw.Draw(im)
    done = []
    for b in boxes:
        t = b["Text"]
        if SKIP.search(t) or not PAT.search(t):
            continue
        x0, y0 = int(b["X"] * SCALE), int(b["Y"] * SCALE)
        x1, y1 = int((b["X"] + b["W"]) * SCALE), int((b["Y"] + b["H"]) * SCALE)
        x0, y0 = max(x0, 3), max(y0, 3)
        x1, y1 = min(x1, im.width - 3), min(y1, im.height - 3)
        if x1 <= x0 or y1 <= y0:
            continue
        if any(abs(x0 - a) < 6 and abs(y0 - c) < 6 for a, c in done):
            continue
        done.append((x0, y0))
        bg = _bg_of(im, x0, y0, x1, y1)
        bbox, ink = _ink_bbox(im, x0, y0, x1, y1, bg)
        if not bbox:
            continue
        if t == "听抖音":  # 图标在上、字在下：只换下面那行字
            rows = [y for y in range(bbox[1], bbox[3])]
            bbox = (bbox[0], bbox[3] - int(15 * SCALE), bbox[2], bbox[3])
        new = replace_names(t)
        ih = bbox[3] - bbox[1]
        size = max(10, int(round(ih / 0.86)))
        weight = "Bold" if t.startswith("Jvideo") or ih > 15 * SCALE else "Medium"
        f = ImageFont.truetype(str(font_path), size)
        try:
            f.set_variation_by_name(weight)
        except Exception:
            pass
        d.rectangle((bbox[0] - 2, bbox[1] - 2, bbox[2] + 2, bbox[3] + 2), fill=bg)
        gb = f.getbbox(new)
        x = bbox[0] - gb[0]
        if t == "听抖音":
            x = (bbox[0] + bbox[2]) / 2 - (gb[2] - gb[0]) / 2 - gb[0]
        d.text((x, bbox[1] - gb[1]), new, font=f, fill=ink)
        # 平台图标：在文字左边，换成通用的品类小方块
        if t in EXACT_ICON or t.startswith("Jvideo · "):
            module = b.get("module", False)
            zw, up, down = (46, 8, 28) if module else ((30, 5, 5) if t.startswith("Jvideo") else (37, 5, 5))
            zx0, zy0 = max(0, bbox[0] - int(zw * SCALE)), max(0, bbox[1] - int(up * SCALE))
            zx1, zy1 = bbox[0] - 3, min(im.height, bbox[3] + int(down * SCALE))
            sb = _saturated_bbox(im, zx0, zy0, zx1, zy1)
            if sb:
                # 整块图标（含白色底板）：在彩色部分周围找非背景区域
                tile, _ = _ink_bbox(im, zx0, zy0, zx1, zy1, bg, thr=18)
                sb = tile or sb
            if sb and min(sb[2] - sb[0], sb[3] - sb[1]) >= 14 * SCALE:
                cat = replace_names(t.replace("Jvideo · ", ""))
                col = CAT_COLOR.get(cat, (150, 140, 130))
                pad = 5
                d.rectangle((sb[0] - pad, sb[1] - pad, sb[2] + pad, sb[3] + pad), fill=bg)
                s = min(sb[2] - sb[0], sb[3] - sb[1])
                cx, cy = (sb[0] + sb[2]) / 2, (sb[1] + sb[3]) / 2
                d.rounded_rectangle((cx - s / 2, cy - s / 2, cx + s / 2, cy + s / 2), radius=s * 0.26, fill=col)
                tri = [(cx - s * 0.16, cy - s * 0.24), (cx - s * 0.16, cy + s * 0.24), (cx + s * 0.26, cy)]
                d.polygon(tri, fill=(255, 255, 255))
    out.parent.mkdir(parents=True, exist_ok=True)
    im.save(out)
    return out


if __name__ == "__main__":
    import sys
    src, dst, font = Path(sys.argv[1]), Path(sys.argv[2]), Path(sys.argv[3])
    for p in sorted(src.glob("*.png")):
        mask_shot(p, font, dst / p.name)
        print(p.name)
