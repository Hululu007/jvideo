#!/usr/bin/env python3
"""渲染 Jvideo 抖音竖版宣传片（分镜见同目录 SCRIPT.md）。

画面全部程序绘制，不使用任何平台的名称、Logo 或截图；
背景音乐与音效用正弦波/噪声合成；字体为 Noto Sans SC（SIL OFL）。

用法：
    python3 promo/douyin/render.py [--out PATH] [--fps 30] [--preview 1.0,5.5,...]
"""
from __future__ import annotations

import argparse
import array
import functools
import math
import os
import random
import subprocess
import sys
import urllib.request
import wave
from pathlib import Path

from PIL import Image, ImageChops, ImageDraw, ImageFilter, ImageFont

ROOT = Path(__file__).resolve().parents[2]
OUT_DIR = ROOT / "build.noindex" / "promo"
FONT_URL = "https://github.com/google/fonts/raw/main/ofl/notosanssc/NotoSansSC%5Bwght%5D.ttf"

W, H = 1080, 1920
DURATION = 30.6

# 官网配色
NIGHT = (21, 19, 17)
PANEL = (34, 31, 28)
PANEL2 = (44, 40, 36)
EDGE = (64, 58, 51)
SHELL = (245, 241, 233)
SOFT = (189, 180, 167)
DIM = (120, 112, 102)
RED = (207, 51, 37)
RED_HI = (240, 84, 62)
PAPER = (245, 243, 239)

# 四类内容的通用配色（刻意避开各平台的品牌色）
CAT = {
    "video": ((232, 163, 61), (196, 112, 30)),
    "drama": ((58, 165, 143), (30, 112, 98)),
    "anime": ((98, 112, 255), (60, 64, 196)),
    "music": ((170, 104, 242), (112, 60, 190)),
}
CAT_ORDER = ["video", "drama", "anime", "music"]
CAT_NAME = {"video": "短视频", "drama": "短剧", "anime": "番剧", "music": "音乐"}

# 关键时间点（秒），画面和音效共用。主段按 150 BPM（一拍 0.4 秒）对齐。
BEATS1 = [0.3, 1.25, 2.2, 3.1]    # 四个窗口弹出
T_TIRED = 4.1                     # 来回切，累不累？
T_SUCK = 5.6                      # 吸入
T_LOGO = 6.05                     # 图标落定
T_INSIDE = 7.3                    # 「短视频 · 短剧 · 番剧 · 音乐」四个小图标
BEAT = 0.4
T_F = 8.6                         # 主段开始
T_MODES = [T_F + i * 4 * BEAT for i in range(4)]  # 四种模式，各 4 拍
T_SEARCH = T_F + 16 * BEAT        # 15.0
T_BOSSSEG = T_SEARCH + 8 * BEAT   # 18.2
T_DETAIL = T_BOSSSEG + 8 * BEAT   # 21.4
T_SIZE = T_DETAIL + 8 * BEAT      # 24.6
T_END = T_SIZE + 6 * BEAT         # 27.0
T_SCROLL = [T_F + 0.75, T_F + 1.25]  # 竖版卡片上滑
T_TYPE = T_SEARCH + 0.35          # 开始打字
T_RESULTS = T_SEARCH + 0.9
T_BOSS = T_BOSSSEG + 1.2          # 按下老板键


# ---------------------------------------------------------------- 工具函数

def clamp(x, a=0.0, b=1.0):
    return a if x < a else b if x > b else x


def prog(t, a, b):
    return clamp((t - a) / (b - a)) if b > a else float(t >= a)


def out_cubic(x):
    return 1 - (1 - x) ** 3


def in_cubic(x):
    return x ** 3


def in_out(x):
    return 4 * x ** 3 if x < 0.5 else 1 - (-2 * x + 2) ** 3 / 2


def out_back(x, s=1.70158):
    x -= 1
    return 1 + (s + 1) * x ** 3 + s * x ** 2


def lerp(a, b, x):
    return a + (b - a) * x


def mix(c1, c2, x):
    return tuple(int(round(lerp(a, b, x))) for a, b in zip(c1, c2))


FONT_PATH: Path | None = None


@functools.lru_cache(maxsize=None)
def font(size, weight="Bold"):
    f = ImageFont.truetype(str(FONT_PATH), size)
    try:
        f.set_variation_by_name(weight)
    except Exception:
        pass
    return f


def ensure_font(path: str | None) -> Path:
    if path:
        return Path(path)
    for cand in (OUT_DIR / "fonts" / "NotoSansSC-VF.ttf",
                 Path.home() / "Library/Fonts/NotoSansSC[wght].ttf"):
        if cand.exists():
            return cand
    dst = OUT_DIR / "fonts" / "NotoSansSC-VF.ttf"
    dst.parent.mkdir(parents=True, exist_ok=True)
    print("下载 Noto Sans SC 可变字体 …", file=sys.stderr)
    urllib.request.urlretrieve(FONT_URL, dst)
    return dst


# ---------------------------------------------------------------- 精灵（抗锯齿小图）

SS = 3  # 形状超采样倍率


def _down(img, size):
    return img.resize(size, Image.LANCZOS)


@functools.lru_cache(maxsize=None)
def rr_mask(w, h, r):
    m = Image.new("L", (w * SS, h * SS), 0)
    ImageDraw.Draw(m).rounded_rectangle((0, 0, w * SS - 1, h * SS - 1), r * SS, fill=255)
    return _down(m, (w, h))


@functools.lru_cache(maxsize=None)
def ellipse_mask(w, h):
    m = Image.new("L", (w * SS, h * SS), 0)
    ImageDraw.Draw(m).ellipse((0, 0, w * SS - 1, h * SS - 1), fill=255)
    return _down(m, (w, h))


def solid(w, h, color, r=0):
    img = Image.new("RGBA", (w, h), color + (255,) if len(color) == 3 else color)
    if r:
        a = img.getchannel("A")
        img.putalpha(ImageChops.multiply(a, rr_mask(w, h, r)))
    return img


@functools.lru_cache(maxsize=None)
def gradient(w, h, c1, c2, r=0, vertical=False):
    g = Image.linear_gradient("L").resize((w, h))
    if not vertical:
        g = Image.linear_gradient("L").rotate(-45, resample=Image.BICUBIC, expand=False).resize((w, h))
    img = Image.composite(Image.new("RGBA", (w, h), c2 + (255,)),
                          Image.new("RGBA", (w, h), c1 + (255,)), g)
    if r:
        img.putalpha(rr_mask(w, h, r))
    return img


@functools.lru_cache(maxsize=None)
def glow(size, color, strength=1.0):
    g = Image.radial_gradient("L").resize((size, size), Image.BICUBIC)
    a = g.point(lambda v: int(clamp((1 - v / 255) ** 2 * strength) * 255))
    img = Image.new("RGBA", (size, size), color + (0,))
    img.putalpha(a)
    return img


@functools.lru_cache(maxsize=None)
def text(s, size, color=SHELL, weight="Bold"):
    """单色文字精灵。"""
    return rich(((s, color),), size, weight)


@functools.lru_cache(maxsize=None)
def rich(segs, size, weight="Bold"):
    """多段颜色的一行文字：segs = ((文字, 颜色), ...)。"""
    f = font(size, weight)
    total = sum(f.getlength(s) for s, _ in segs)
    asc, desc = f.getmetrics()
    pad = size // 4
    img = Image.new("RGBA", (int(math.ceil(total)) + pad * 2, asc + desc + pad * 2), (0, 0, 0, 0))
    d = ImageDraw.Draw(img)
    x = pad
    for s, c in segs:
        d.text((x, pad), s, font=f, fill=c)
        x += f.getlength(s)
    return img


def blit(canvas, sprite, cx, cy, scale=1.0, alpha=1.0, rot=0.0):
    """以 (cx, cy) 为中心把精灵合成到画布上。"""
    if alpha <= 0.003 or scale <= 0.003:
        return
    img = sprite
    if abs(scale - 1) > 1e-3:
        w = max(1, int(round(img.width * scale)))
        h = max(1, int(round(img.height * scale)))
        img = img.resize((w, h), Image.BICUBIC)
    if abs(rot) > 0.05:
        img = img.rotate(rot, resample=Image.BICUBIC, expand=True)
    if alpha < 0.999:
        img = img.copy()
        img.putalpha(img.getchannel("A").point(lambda v: int(v * alpha)))
    x = int(round(cx - img.width / 2))
    y = int(round(cy - img.height / 2))
    if x >= canvas.width or y >= canvas.height or x + img.width <= 0 or y + img.height <= 0:
        return
    canvas.alpha_composite(img, dest=(max(x, 0), max(y, 0)),
                           source=(max(-x, 0), max(-y, 0)))


def fade_layer(layer, alpha):
    if alpha >= 0.999:
        return layer
    layer = layer.copy()
    layer.putalpha(layer.getchannel("A").point(lambda v: int(v * alpha)))
    return layer


# ---------------------------------------------------------------- 图形

def _poly(d, pts, s, fill):
    d.polygon([(x * s, y * s) for x, y in pts], fill=fill)


@functools.lru_cache(maxsize=None)
def glyph(kind, size, color=SHELL):
    """白色线性图标：play / clapper / tv / note / search / heart / chat / share。"""
    s = SS
    n = size * s
    img = Image.new("RGBA", (n, n), (0, 0, 0, 0))
    d = ImageDraw.Draw(img)
    u = size / 100  # 以 100 为单位的坐标
    c = color + (255,)
    lw = int(9 * u * s)
    if kind == "play":
        _poly(d, [(32 * u, 22 * u), (32 * u, 78 * u), (80 * u, 50 * u)], s, c)
    elif kind == "clapper":
        d.rounded_rectangle((16 * u * s, 42 * u * s, 84 * u * s, 82 * u * s), int(6 * u * s), fill=c)
        _poly(d, [(16 * u, 26 * u), (82 * u, 14 * u), (84 * u, 32 * u), (18 * u, 44 * u)], s, c)
        for i in range(3):
            x = 30 + i * 18
            # 场记板上的斜纹：挖空成透明
            _poly(d, [(x * u, 23 * u), ((x + 8) * u, 21.5 * u), ((x + 2) * u, 40 * u), ((x - 6) * u, 41.5 * u)],
                  s, (0, 0, 0, 0))
    elif kind == "tv":
        d.rounded_rectangle((14 * u * s, 30 * u * s, 86 * u * s, 82 * u * s), int(10 * u * s), outline=c, width=lw)
        d.line((36 * u * s, 14 * u * s, 50 * u * s, 30 * u * s), fill=c, width=lw)
        d.line((64 * u * s, 14 * u * s, 50 * u * s, 30 * u * s), fill=c, width=lw)
        _poly(d, [(42 * u, 45 * u), (42 * u, 67 * u), (61 * u, 56 * u)], s, c)
    elif kind == "note":
        d.ellipse((18 * u * s, 62 * u * s, 42 * u * s, 84 * u * s), fill=c)
        d.ellipse((58 * u * s, 54 * u * s, 82 * u * s, 76 * u * s), fill=c)
        d.rectangle((35 * u * s, 22 * u * s, 42 * u * s, 74 * u * s), fill=c)
        d.rectangle((75 * u * s, 14 * u * s, 82 * u * s, 66 * u * s), fill=c)
        _poly(d, [(35 * u, 22 * u), (82 * u, 14 * u), (82 * u, 28 * u), (35 * u, 36 * u)], s, c)
    elif kind == "search":
        d.ellipse((14 * u * s, 14 * u * s, 66 * u * s, 66 * u * s), outline=c, width=int(10 * u * s))
        d.line((58 * u * s, 58 * u * s, 84 * u * s, 84 * u * s), fill=c, width=int(12 * u * s))
    elif kind == "heart":
        d.ellipse((14 * u * s, 22 * u * s, 52 * u * s, 60 * u * s), fill=c)
        d.ellipse((48 * u * s, 22 * u * s, 86 * u * s, 60 * u * s), fill=c)
        _poly(d, [(16 * u, 48 * u), (84 * u, 48 * u), (50 * u, 84 * u)], s, c)
    elif kind == "chat":
        d.ellipse((14 * u * s, 18 * u * s, 86 * u * s, 76 * u * s), fill=c)
        _poly(d, [(24 * u, 62 * u), (20 * u, 88 * u), (44 * u, 72 * u)], s, c)
    elif kind == "share":
        _poly(d, [(18 * u, 76 * u), (30 * u, 40 * u), (56 * u, 40 * u), (56 * u, 22 * u),
                  (86 * u, 50 * u), (56 * u, 78 * u), (56 * u, 60 * u), (36 * u, 58 * u)], s, c)
    elif kind == "pip":
        d.rounded_rectangle((10 * u * s, 18 * u * s, 90 * u * s, 82 * u * s), int(10 * u * s), outline=c, width=lw)
        d.rounded_rectangle((48 * u * s, 48 * u * s, 80 * u * s, 72 * u * s), int(5 * u * s), fill=c)
    elif kind == "theme":
        d.ellipse((16 * u * s, 16 * u * s, 84 * u * s, 84 * u * s), outline=c, width=lw)
        d.pieslice((16 * u * s, 16 * u * s, 84 * u * s, 84 * u * s), 90, 270, fill=c)
    elif kind == "resume":
        d.arc((16 * u * s, 16 * u * s, 84 * u * s, 84 * u * s), 40, 320, fill=c, width=lw)
        _poly(d, [(62 * u, 8 * u), (90 * u, 26 * u), (60 * u, 40 * u)], s, c)
        _poly(d, [(44 * u, 36 * u), (44 * u, 64 * u), (66 * u, 50 * u)], s, c)
    elif kind == "keys":
        d.rounded_rectangle((8 * u * s, 26 * u * s, 92 * u * s, 76 * u * s), int(10 * u * s), outline=c, width=lw)
        for row, y in enumerate((38, 52)):
            for k in range(5 - row):
                x = 20 + k * 14 + row * 7
                d.rectangle((x * u * s, y * u * s, (x + 7) * u * s, (y + 6) * u * s), fill=c)
        d.rectangle((32 * u * s, 64 * u * s, 68 * u * s, 69 * u * s), fill=c)
    return _down(img, (size, size))


@functools.lru_cache(maxsize=None)
def outlined(s, size, color=(255, 255, 255)):
    """带黑描边的弹幕文字。"""
    f = font(size, "Bold")
    asc, desc = f.getmetrics()
    img = Image.new("RGBA", (int(f.getlength(s)) + 12, asc + desc + 12), (0, 0, 0, 0))
    ImageDraw.Draw(img).text((6, 6), s, font=f, fill=color, stroke_width=3, stroke_fill=(0, 0, 0, 200))
    return img


GLYPH_OF = {"video": "play", "drama": "clapper", "anime": "tv", "music": "note"}


@functools.lru_cache(maxsize=None)
def app_tile(cat, size):
    c1, c2 = CAT[cat]
    tile = gradient(size, size, c1, c2, int(size * 0.24)).copy()
    g = glyph(GLYPH_OF[cat], int(size * 0.62))
    tile.alpha_composite(g, ((size - g.width) // 2, (size - g.height) // 2))
    return tile


@functools.lru_cache(maxsize=None)
def jvideo_icon(size):
    img = Image.open(ROOT / "resources" / "icon.png").convert("RGBA")
    img = img.crop(img.getbbox())
    return img.resize((size, size), Image.LANCZOS)


@functools.lru_cache(maxsize=None)
def window_frame(w, h, title, tint=None, r=28):
    """深色桌面窗口外壳（含标题栏）。"""
    img = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    img.alpha_composite(solid(w, h, EDGE, r))
    img.alpha_composite(solid(w - 4, h - 4, PANEL, r - 2), (2, 2))
    bar = 64
    top = solid(w - 4, bar, tint or PANEL2, r - 2)
    top = top.crop((0, 0, w - 4, bar))
    img.alpha_composite(top, (2, 2))
    img.alpha_composite(solid(w - 4, bar - r, tint or PANEL2), (2, 2 + r))
    for i, col in enumerate(((236, 106, 94), (244, 190, 80), (98, 197, 84))):
        img.alpha_composite(solid(18, 18, col, 9), (28 + i * 30, 25))
    t = text(title, 28, SHELL if tint else SOFT, "Medium")
    img.alpha_composite(t, ((w - t.width) // 2, 2 + (bar - t.height) // 2))
    return img


@functools.lru_cache(maxsize=None)
def app_window(cat, w=600, h=420):
    """痛点段落里各开一个的「单平台 App」窗口。"""
    c1, c2 = CAT[cat]
    img = window_frame(w, h, f"{CAT_NAME[cat]} App", tint=mix(c2, PANEL, 0.35)).copy()
    tile = app_tile(cat, 120)
    img.alpha_composite(tile, (44, 110))
    for i, ww in enumerate((300, 360, 220)):
        img.alpha_composite(solid(ww, 22, PANEL2, 11), (200, 124 + i * 40))
    for i in range(3):
        img.alpha_composite(gradient(160, 110, mix(c1, PANEL, 0.2), mix(c2, PANEL, 0.55), 14),
                           (44 + i * 180, 268))
    return img


@functools.lru_cache(maxsize=None)
def scene_art(seed, w, h, r=24):
    """抽象「视频画面」：渐变天空 + 太阳 + 山丘，代替任何真实内容。"""
    rnd = random.Random(seed)
    palettes = [
        ((255, 154, 98), (140, 50, 110)), ((88, 196, 220), (36, 60, 140)),
        ((255, 210, 120), (220, 90, 70)), ((140, 220, 170), (40, 110, 120)),
        ((200, 160, 255), (70, 50, 150)), ((255, 180, 200), (120, 60, 140)),
    ]
    c1, c2 = palettes[seed % len(palettes)]
    img = gradient(w, h, c1, c2, 0, vertical=True).copy()
    d = Image.new("RGBA", (w * 2, h * 2), (0, 0, 0, 0))
    dd = ImageDraw.Draw(d)
    sr = int(min(w, h) * rnd.uniform(0.16, 0.24))
    sx, sy = int(w * rnd.uniform(0.3, 0.7)), int(h * rnd.uniform(0.25, 0.45))
    dd.ellipse(((sx - sr) * 2, (sy - sr) * 2, (sx + sr) * 2, (sy + sr) * 2), fill=(255, 246, 225, 230))
    for k, shade in enumerate((0.55, 0.75)):
        base = h * (0.62 + 0.13 * k)
        pts = [(0, h * 2)]
        for i in range(9):
            x = w * i / 8
            y = base - rnd.uniform(0, h * 0.14)
            pts.append((x * 2, y * 2))
        pts.append((w * 2, h * 2))
        dd.polygon(pts, fill=mix(c2, NIGHT, shade) + (255,))
    img.alpha_composite(d.resize((w, h), Image.LANCZOS))
    if r:
        img.putalpha(rr_mask(w, h, r))
    return img


@functools.lru_cache(maxsize=None)
def pill(label, size=40, fg=SHELL, bg=PANEL2, padx=34, pady=18, border=None):
    t = text(label, size, fg, "Medium")
    w, h = t.width + padx * 2 - size // 2, t.height + pady * 2 - size // 2
    img = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    if border:
        img.alpha_composite(solid(w, h, border, h // 2))
        img.alpha_composite(solid(w - 4, h - 4, bg, h // 2 - 2), (2, 2))
    else:
        img.alpha_composite(solid(w, h, bg, h // 2))
    img.alpha_composite(t, ((w - t.width) // 2, (h - t.height) // 2))
    return img


@functools.lru_cache(maxsize=None)
def keycap(label, pressed=False):
    w, h = 340, 168
    img = Image.new("RGBA", (w, h + 22), (0, 0, 0, 0))
    off = 14 if pressed else 0
    img.alpha_composite(solid(w, h, (12, 11, 10), 30), (0, 22))
    face = gradient(w, h - 8, RED_HI if pressed else (70, 64, 57), RED if pressed else (46, 42, 38), 30)
    img.alpha_composite(face, (0, off))
    t = text(label, 52, SHELL, "Bold")
    img.alpha_composite(t, ((w - t.width) // 2, off + (h - 8 - t.height) // 2))
    return img


@functools.lru_cache(maxsize=None)
def spreadsheet(w, h):
    """老板键之后露出来的「工作中」表格窗口。"""
    img = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    img.alpha_composite(solid(w, h, (210, 204, 194), 28))
    img.alpha_composite(solid(w - 4, h - 4, PAPER, 26), (2, 2))
    img.alpha_composite(solid(w - 4, 64, (228, 223, 214)).crop((0, 0, w - 4, 64)), (2, 2))
    hdr = text("第四季度汇总.xlsx", 28, (90, 84, 76), "Medium")
    img.alpha_composite(hdr, ((w - hdr.width) // 2, 2 + (64 - hdr.height) // 2))
    d = ImageDraw.Draw(img)
    x0, y0, cw, ch = 30, 110, (w - 60) // 5, 62
    rows = (h - y0 - 30) // ch
    d.rectangle((x0, y0, x0 + cw * 5, y0 + ch), fill=(232, 240, 228))
    for i in range(6):
        d.line((x0 + cw * i, y0, x0 + cw * i, y0 + ch * rows), fill=(214, 208, 198), width=2)
    for j in range(rows + 1):
        d.line((x0, y0 + ch * j, x0 + cw * 5, y0 + ch * j), fill=(214, 208, 198), width=2)
    rnd = random.Random(7)
    for j in range(rows):
        for i in range(5):
            if j == 0:
                bw = cw * 0.5
                col = (110, 140, 100)
            else:
                bw = cw * rnd.uniform(0.3, 0.7)
                col = (170, 162, 150) if i else (130, 122, 112)
            img.alpha_composite(solid(int(bw), 14, col, 7), (x0 + cw * i + 18, y0 + ch * j + 24))
    return img


# ---------------------------------------------------------------- 背景

@functools.lru_cache(maxsize=None)
def background():
    bg = Image.new("RGBA", (W, H), NIGHT + (255,))
    bg.alpha_composite(glow(1600, (90, 40, 30), 0.55), (W // 2 - 800, -560))
    bg.alpha_composite(glow(1400, (60, 40, 30), 0.35), (W // 2 - 700, H - 600))
    return bg


# ---------------------------------------------------------------- 场景

WIN_POS = [(400, 640), (640, 760), (430, 900), (660, 1030)]


def caption(canvas, segs, t, t0, y=1290, size=84, t1=None, punch=False, fade=0.1):
    """底部大字：从下方滑入；t1 时淡出（fade 秒内消失）。"""
    a = out_cubic(prog(t, t0, t0 + 0.22))
    if t1 is not None:
        a *= 1 - prog(t, t1, t1 + fade)
    if a <= 0:
        return
    sc = lerp(1.25, 1.0, out_cubic(prog(t, t0, t0 + 0.3))) if punch else 1.0
    blit(canvas, rich(segs, size), W / 2, y + (1 - a) * 40, scale=sc, alpha=a)


def scene_pain(canvas, t):
    """0–8.6s：四个 App → 累不累 → 吸进一个窗口。"""
    # 顶部引子
    hook_a = prog(t, 0.0, 0.3) * (1 - prog(t, T_TIRED, T_TIRED + 0.25))
    blit(canvas, text("你是不是也这样？", 50, SOFT, "Medium"), W / 2, 300, alpha=hook_a)

    suck = in_cubic(prog(t, T_SUCK, T_SUCK + 0.5))
    shake = prog(t, T_TIRED, T_TIRED + 0.1) * (1 - prog(t, T_SUCK - 0.1, T_SUCK))
    rnd = random.Random(int(t * 30))
    for i, cat in enumerate(CAT_ORDER):
        b = BEATS1[i]
        if t < b:
            continue
        p = prog(t, b, b + 0.35)
        sc = lerp(0.55, 1.0, out_back(p)) if p < 1 else 1.0
        x, y = WIN_POS[i]
        x += rnd.uniform(-12, 12) * shake
        y += rnd.uniform(-8, 8) * shake
        rot = rnd.uniform(-1.5, 1.5) * shake
        if suck > 0:
            x, y = lerp(x, W / 2, suck), lerp(y, 760, suck)
            sc *= lerp(1, 0.12, suck)
            rot += 25 * suck * (1 if i % 2 else -1)
        blit(canvas, app_window(cat), x, y, scale=sc, alpha=min(1, p * 3) * (1 - prog(suck, 0.85, 1)), rot=rot)

    # 堆满的「任务栏」
    bar_a = prog(t, 0.1, 0.4) * (1 - prog(t, T_SUCK, T_SUCK + 0.3))
    if bar_a > 0:
        bar = solid(760, 130, PANEL2, 36)
        blit(canvas, bar, W / 2, 1500, alpha=bar_a * 0.95)
        for i, cat in enumerate(CAT_ORDER):
            b = BEATS1[i]
            p = prog(t, b + 0.05, b + 0.35)
            if p <= 0:
                continue
            blit(canvas, app_tile(cat, 90), W / 2 - 225 + i * 150, 1500 + (1 - out_back(p)) * 50,
                 alpha=bar_a * min(1, p * 3))
            # 「正在运行」小点
            blit(canvas, solid(12, 12, SOFT, 6), W / 2 - 225 + i * 150, 1557, alpha=bar_a * p)

    lines = [
        ((("刷视频，", SHELL), ("开一个 App", RED_HI)),),
        ((("追短剧，", SHELL), ("再开一个", RED_HI)),),
        ((("看番剧，", SHELL), ("又开一个", RED_HI)),),
        ((("听首歌，", SHELL), ("还得一个", RED_HI)),),
    ]
    for i, (segs,) in enumerate(lines):
        t0 = BEATS1[i]
        t1 = BEATS1[i + 1] - 0.1 if i < 3 else T_TIRED - 0.1
        caption(canvas, segs, t, t0, t1=t1)
    caption(canvas, (("来回切，", SHELL), ("累不累？", RED_HI)), t, T_TIRED, size=104,
            t1=T_SUCK + 0.15, punch=True)

    # 吸入之后：一个窗口
    if t >= T_LOGO - 0.1:
        p = prog(t, T_LOGO, T_LOGO + 0.5)
        ring = prog(t, T_LOGO, T_LOGO + 0.9)
        exit_a = 1 - prog(t, T_F - 0.25, T_F)
        blit(canvas, glow(900, RED, 0.5), W / 2, 760, scale=lerp(0.4, 1.1, out_cubic(ring)),
             alpha=(1 - ring) * 0.9 * exit_a)
        blit(canvas, glow(700, (120, 50, 35), 0.6), W / 2, 760, alpha=out_cubic(p) * 0.7 * exit_a)
        blit(canvas, jvideo_icon(380), W / 2, 760 - (1 - exit_a) * 60,
             scale=out_back(p, 2.2) if p < 1 else 1, alpha=min(1, p * 4) * exit_a)
        wm = prog(t, T_LOGO + 0.2, T_LOGO + 0.5)
        blit(canvas, text("Jvideo", 76, SHELL, "Bold"), W / 2, 1020 + (1 - out_cubic(wm)) * 30 - (1 - exit_a) * 60,
             alpha=wm * exit_a)
        caption(canvas, (("现在，", SHELL), ("一个窗口", RED_HI), ("就够了", SHELL)), t,
                T_LOGO + 0.35, y=1200, size=92, t1=T_F - 0.25)
        # 里面装着什么：四个小图标依次亮起
        for i, cat in enumerate(CAT_ORDER):
            q = prog(t, T_INSIDE + i * 0.15, T_INSIDE + i * 0.15 + 0.35)
            if q <= 0:
                continue
            x = W / 2 + (i - 1.5) * 200
            blit(canvas, app_tile(cat, 96), x, 1380, scale=out_back(q) if q < 1 else 1,
                 alpha=min(1, q * 3) * exit_a)
            blit(canvas, text(CAT_NAME[cat], 34, SOFT, "Medium"), x, 1468, alpha=q * exit_a)


# --- 卖点段落：同一个窗口，内容切换

FW, FH = 900, 1040
FX, FY = W // 2, 1030
BAR = 66


def content_video(t, w, h):
    """01：竖版视频一条接一条。"""
    layer = Image.new("RGBA", (w, h), PANEL + (255,))
    pos = sum(in_out(prog(t, s, s + 0.32)) for s in T_SCROLL)
    cur = min(int(pos), 2)
    # 虚化背景：用当前画面放大模糊
    backdrop = scene_art(10 + cur, 90, 104, 0).filter(ImageFilter.GaussianBlur(6)).resize((w, h), Image.BICUBIC)
    backdrop = fade_layer(backdrop, 0.45)
    layer.alpha_composite(backdrop)
    cw, ch = 500, 888
    for i in range(3):
        y = h / 2 + (i - pos) * (ch + 40)
        if -ch < y < h + ch:
            card = scene_art(10 + i, cw, ch, 26).copy()
            # 标题占位条
            card.alpha_composite(solid(260, 26, (255, 255, 255, 220), 13), (34, ch - 150))
            card.alpha_composite(solid(360, 20, (255, 255, 255, 150), 10), (34, ch - 106))
            card.alpha_composite(solid(cw - 68, 6, (255, 255, 255, 90), 3), (34, ch - 50))
            prog_w = int((cw - 68) * clamp((t - T_F) / 3 + i * 0.3, 0.05, 1))
            card.alpha_composite(solid(prog_w, 6, SHELL, 3), (34, ch - 50))
            for k, g in enumerate(("heart", "chat", "share")):
                card.alpha_composite(glyph(g, 64), (cw - 92, int(ch * 0.42) + k * 112))
            blit(layer, card, w / 2, y)
    return layer


def content_search(t, w, h):
    """05：一次搜索，结果按平台分组。"""
    layer = Image.new("RGBA", (w, h), PANEL + (255,))
    sb = Image.new("RGBA", (w - 80, 92), (0, 0, 0, 0))
    sb.alpha_composite(solid(w - 80, 92, (60, 55, 49), 46))
    sb.alpha_composite(solid(w - 84, 88, PANEL2, 44), (2, 2))
    sb.alpha_composite(glyph("search", 44, SOFT), (30, 24))
    q = "夏天"
    n = int(clamp((t - T_TYPE) / 0.2, 0, len(q)))
    typed = q[:n]
    if typed:
        tt = text(typed, 40, SHELL, "Medium")
        sb.alpha_composite(tt, (92, (92 - tt.height) // 2))
        cx = 92 + tt.width - 10
    else:
        ph = text("在所有来源中搜索", 36, DIM, "Regular")
        sb.alpha_composite(ph, (92, (92 - ph.height) // 2))
        cx = 96
    if int(t * 3) % 2 == 0 or t < T_RESULTS:
        sb.alpha_composite(solid(4, 44, RED_HI, 2), (cx, 24))
    layer.alpha_composite(sb, (40, 36))

    y0 = 168
    for gi, cat in enumerate(CAT_ORDER):
        p = out_cubic(prog(t, T_RESULTS + gi * 0.13, T_RESULTS + gi * 0.13 + 0.35))
        if p <= 0:
            continue
        group = Image.new("RGBA", (w - 80, 196), (0, 0, 0, 0))
        c1, c2 = CAT[cat]
        group.alpha_composite(app_tile(cat, 44), (0, 6))
        group.alpha_composite(text(CAT_NAME[cat], 34, SHELL, "Bold"), (52, -6))
        cnt = text(f"{[12, 8, 5, 20][gi]} 条结果", 26, DIM, "Regular")
        group.alpha_composite(cnt, (w - 80 - cnt.width, 0))
        if cat == "music":
            for k in range(3):
                yy = 66 + k * 42
                group.alpha_composite(gradient(34, 34, c1, c2, 8), (0, yy))
                group.alpha_composite(solid([300, 240, 280][k], 16, (90, 84, 76), 8), (52, yy + 9))
                group.alpha_composite(solid(70, 14, (70, 65, 58), 7), (w - 160, yy + 10))
        else:
            sizes = {"video": (176, 120), "drama": (100, 132), "anime": (230, 130)}[cat]
            tw, th = sizes
            k = 0
            x = 0
            while x + tw <= w - 80:
                group.alpha_composite(scene_art(gi * 7 + k + 3, tw, th, 14), (x, 62))
                x += tw + 18
                k += 1
        blit(layer, group, w / 2, y0 + gi * 206 + 98 + (1 - p) * 40, alpha=p)
    return layer


def content_drama(t, w, h):
    """02：短剧海报墙 + 继续观看。"""
    t0 = T_MODES[1]
    layer = Image.new("RGBA", (w, h), PANEL + (255,))
    # 继续观看
    cont = Image.new("RGBA", (w - 80, 150), (0, 0, 0, 0))
    cont.alpha_composite(solid(w - 80, 150, PANEL2, 22))
    cont.alpha_composite(scene_art(31, 90, 120, 12), (16, 15))
    cont.alpha_composite(text("继续观看", 30, SOFT, "Medium"), (124, 14))
    cont.alpha_composite(rich((("看到 ", SHELL), ("第 12 集", RED_HI)), 40), (122, 58))
    bw = w - 80 - 124 - 40
    cont.alpha_composite(solid(bw, 8, (70, 64, 57), 4), (134, 124))
    cont.alpha_composite(solid(int(bw * 12 / 80), 8, RED_HI, 4), (134, 124))
    cont.alpha_composite(glyph("play", 56, SHELL), (w - 80 - 76, 30))
    p = out_cubic(prog(t, t0 + 0.15, t0 + 0.5))
    blit(layer, cont, w / 2, 40 + 75 + (1 - p) * 30, alpha=p)
    # 海报墙
    pw, ph, gap = 248, 340, 26
    x0 = (w - (pw * 3 + gap * 2)) // 2
    for k in range(6):
        r, c = divmod(k, 3)
        q = out_cubic(prog(t, t0 + 0.3 + k * 0.07, t0 + 0.6 + k * 0.07))
        if q <= 0:
            continue
        poster = scene_art(40 + k, pw, ph, 18).copy()
        badge = pill(f"全 {[60, 80, 72, 100, 45, 90][k]} 集", 22, SHELL, (0, 0, 0, 150), 16, 8)
        poster.alpha_composite(badge, (pw - badge.width - 10, 10))
        poster.alpha_composite(solid(150, 18, (255, 255, 255, 210), 9), (16, ph - 58))
        poster.alpha_composite(solid(100, 14, (255, 255, 255, 140), 7), (16, ph - 30))
        blit(layer, poster, x0 + c * (pw + gap) + pw / 2, 240 + r * (ph + gap) + ph / 2 + (1 - q) * 40, alpha=q)
    return layer


DANMAKU = ["前方高能", "名场面来了", "哈哈哈哈哈", "这段能看十遍", "打卡", "太燃了吧",
           "画质好清楚", "弹幕护体", "第三遍了", "BGM 好评"]


def content_anime(t, w, h):
    """03：横版视频 + 飞过的弹幕。"""
    t0 = T_MODES[2]
    layer = Image.new("RGBA", (w, h), (10, 9, 8, 255))
    aw, ah = w - 60, int((w - 60) * 9 / 16)
    art = scene_art(5, aw, ah, 18).copy()
    rnd = random.Random(3)
    for i, s in enumerate(DANMAKU):
        lane = i % 5
        start = t0 - 0.6 + i * 0.22 + rnd.uniform(0, 0.15)
        speed = rnd.uniform(380, 520)
        x = aw - (t - start) * speed
        sp = outlined(s, 34 if i % 3 else 40, (255, 255, 255) if i % 4 else (255, 214, 120))
        if -sp.width < x < aw:
            blit(art, sp, x + sp.width / 2, 40 + lane * 58)
    art.putalpha(rr_mask(aw, ah, 18))
    layer.alpha_composite(art, (30, 60))
    by = 60 + ah + 36
    layer.alpha_composite(solid(aw, 8, (70, 64, 57), 4), (30, by))
    pw = int(aw * (0.42 + 0.1 * prog(t, t0, t0 + 1.6)))
    layer.alpha_composite(solid(pw, 8, RED_HI, 4), (30, by))
    layer.alpha_composite(solid(22, 22, SHELL, 11), (30 + pw - 11, by - 7))
    layer.alpha_composite(solid(420, 30, (80, 74, 66), 15), (30, by + 48))
    # 弹幕设置
    chips = ["合并重复", "屏蔽词", "描边", "字号", "不透明度"]
    x = 30
    for k, c in enumerate(chips):
        q = prog(t, t0 + 0.35 + k * 0.1, t0 + 0.6 + k * 0.1)
        on = k < 3
        chip = pill(c, 28, SHELL if on else SOFT, RED if on else PANEL2, 26, 12, border=None if on else EDGE)
        if x + chip.width > w - 400:  # 给右下角的小窗留位置
            break
        blit(layer, chip, x + chip.width / 2, by + 140, alpha=q)
        x += chip.width + 14
    # 小窗
    q = out_back(prog(t, t0 + 0.7, t0 + 1.05))
    if q > 0:
        mini = Image.new("RGBA", (330, 220), (0, 0, 0, 0))
        mini.alpha_composite(solid(330, 220, EDGE, 18))
        mini.alpha_composite(scene_art(6, 322, 178, 14), (4, 4))
        mini.alpha_composite(text("小窗播放中", 24, SOFT, "Medium"), (14, 182))
        blit(layer, mini, w - 30 - 165, h - 40 - 110, scale=max(q, 0.01), alpha=clamp(q * 2))
        blit(layer, rich((("翻别的页面，", SOFT), ("小窗接着播", SHELL)), 32), 30 + 220, h - 40 - 110,
             alpha=clamp(q))
    return layer


LYRICS = [
    ("晚风把街灯一盏盏点亮", "The evening wind lights up the street"),
    ("我在窗边等一首歌", "By the window, waiting for a song"),
    ("把今天的疲惫都放下", "Let go of all of today's weight"),
    ("让旋律替我说完", "Let the melody say the rest"),
    ("明天还会有好天气", "Tomorrow will be bright again"),
    ("", ""),
]


def content_music(t, w, h):
    """04：双语滚动歌词（歌词为原创示意文字）。"""
    t0 = T_MODES[3]
    layer = Image.new("RGBA", (w, h), PANEL + (255,))
    c1, c2 = CAT["music"]
    backdrop = gradient(w, h, mix(c2, NIGHT, 0.55), NIGHT, 0, vertical=True)
    layer.alpha_composite(backdrop)
    cover = gradient(250, 250, c1, c2, 24).copy()
    cover.alpha_composite(glyph("note", 150), (50, 50))
    layer.alpha_composite(cover, (60, 50))
    layer.alpha_composite(solid(300, 34, (230, 222, 240), 17), (340, 90))
    layer.alpha_composite(solid(200, 24, (150, 140, 170), 12), (340, 146))
    layer.alpha_composite(pill("极高音质", 24, SHELL, (0, 0, 0, 0), 16, 8, border=SOFT), (340, 196))
    pos = 0.0
    for k in range(3):
        pos += in_out(prog(t, t0 + 0.4 + k * 0.4, t0 + 0.65 + k * 0.4))
    cy = 560
    for i, (zh, en) in enumerate(LYRICS):
        if not zh:
            continue
        d = i - pos
        if abs(d) > 1.8:
            continue
        y = cy + d * 128
        focus = clamp(1 - abs(d))
        a = clamp(1 - abs(d) / 1.8)
        blit(layer, text(zh, 48, mix(DIM, SHELL, focus), "Bold"), w / 2, y, scale=lerp(0.82, 1, focus), alpha=a)
        blit(layer, text(en, 28, mix(DIM, SOFT, focus), "Regular"), w / 2, y + 48, scale=lerp(0.85, 1, focus),
             alpha=a)
    by = h - 120
    layer.alpha_composite(solid(w - 120, 8, (90, 80, 100), 4), (60, by))
    pw = int((w - 120) * (0.35 + 0.08 * prog(t, t0, t0 + 1.6)))
    layer.alpha_composite(solid(pw, 8, SHELL, 4), (60, by))
    layer.alpha_composite(glyph("play", 64, SHELL), (w // 2 - 32, by + 22))
    return layer


def content_boss(t, w, h):
    """06：横版播放中的视频。"""
    layer = Image.new("RGBA", (w, h), (10, 9, 8, 255))
    art = scene_art(4, w - 60, int((w - 60) * 9 / 16), 18)
    layer.alpha_composite(art, (30, 120))
    by = 120 + art.height + 40
    layer.alpha_composite(solid(w - 60, 8, (70, 64, 57), 4), (30, by))
    pw = int((w - 60) * (0.3 + 0.15 * clamp((t - T_BOSSSEG) / 1.5)))
    layer.alpha_composite(solid(pw, 8, RED_HI, 4), (30, by))
    layer.alpha_composite(solid(22, 22, SHELL, 11), (30 + pw - 11, by - 7))
    layer.alpha_composite(solid(420, 30, (80, 74, 66), 15), (30, by + 50))
    layer.alpha_composite(solid(300, 22, (60, 55, 49), 11), (30, by + 100))
    for k in range(3):
        layer.alpha_composite(scene_art(20 + k, 260, 150, 14), (30 + k * 290, by + 170))
    return layer


@functools.lru_cache(maxsize=None)
def feature_frame():
    return window_frame(FW, FH, "Jvideo")


def compose_window(content, alpha=1.0):
    win = feature_frame().copy()
    cw, ch = FW - 4, FH - BAR - 2
    m = rr_mask(cw, ch + 30, 26).crop((0, 30, cw, ch + 30))
    content = content.copy()
    content.putalpha(ImageChops.multiply(content.getchannel("A"), m))
    win.alpha_composite(content, (2, BAR))
    return fade_layer(win, alpha)


@functools.lru_cache(maxsize=None)
def mode_tab(label, active):
    return pill(label, 26, SHELL if active else SOFT, RED if active else PANEL2, 22, 10)


SEGMENTS = [
    # (开始, 结束, 编号, 标题, 副标题, 内容)
    (T_MODES[0], T_MODES[1], "01", (("大屏", SHELL), ("刷短视频", RED_HI)), "一条接一条，手机可以放下了", content_video),
    (T_MODES[1], T_MODES[2], "02", (("短剧", SHELL), ("免登录看", RED_HI)), "免费短剧和漫剧，看到第几集都记得", content_drama),
    (T_MODES[2], T_MODES[3], "03", (("番剧弹幕", SHELL), ("一样不少", RED_HI)), "直播、弹幕、小窗播放都在", content_anime),
    (T_MODES[3], T_SEARCH, "04", (("歌词", SHELL), ("跟着唱", RED_HI)), "中英双语歌词，唱到哪亮到哪", content_music),
    (T_SEARCH, T_BOSSSEG, "05", (("一次搜索，", SHELL), ("四个平台", RED_HI)), "结果按平台分好组，不用挨个 App 找", content_search),
    (T_BOSSSEG, T_DETAIL, "06", (("老板键，", SHELL), ("一键隐身", RED_HI)), "按一下就暂停、收进托盘，就当没看过", content_boss),
]


def scene_features(canvas, t):
    if t < T_F - 0.05 or t > T_DETAIL + 0.3:
        return
    exit_a = 1 - prog(t, T_DETAIL - 0.2, T_DETAIL + 0.05)
    # 标题区
    for i, (a0, a1, num, head, sub, _) in enumerate(SEGMENTS):
        a = out_cubic(prog(t, a0 + 0.05, a0 + 0.3))
        a *= exit_a if i == len(SEGMENTS) - 1 else 1 - prog(t, a1 - 0.12, a1)
        if a <= 0:
            continue
        dy = (1 - a) * 36
        blit(canvas, pill(num, 32, SHELL, RED, 26, 12), W / 2, 260 + dy, alpha=a)
        blit(canvas, rich(head, 88), W / 2, 372 + dy, alpha=a)
        blit(canvas, text(sub, 38, SOFT, "Medium"), W / 2, 466 + dy, alpha=a)

    enter = out_cubic(prog(t, T_F, T_F + 0.45))
    wy = FY + (1 - enter) * 700
    cw, ch = FW - 4, FH - BAR - 2

    # 当前段落与上一段交叉淡化
    idx = max(i for i, sg in enumerate(SEGMENTS) if t >= sg[0] - 0.1 or i == 0)
    seg = SEGMENTS[idx]
    content = seg[5](t, cw, ch)
    x = prog(t, seg[0] - 0.1, seg[0] + 0.15)
    if idx > 0 and x < 1:
        content = Image.blend(SEGMENTS[idx - 1][5](t, cw, ch), content, x)

    if t < T_BOSSSEG - 0.1:
        win = compose_window(content)
        # 四种模式期间，标题栏里显示模式切换标签
        tab_a = 1 - prog(t, T_SEARCH - 0.1, T_SEARCH + 0.15)
        if tab_a > 0:
            cur = min(3, max(0, idx))
            bar = solid(560, 50, PANEL2)
            labels = [CAT_NAME[c] for c in CAT_ORDER]
            tabs = [mode_tab(l, k == cur) for k, l in enumerate(labels)]
            tw = sum(tb.width for tb in tabs) + 12 * 3
            x0 = (FW - tw) // 2
            strip = Image.new("RGBA", (FW, BAR), (0, 0, 0, 0))
            strip.alpha_composite(bar, ((FW - 560) // 2, (BAR - 50) // 2 + 2))
            for tb in tabs:
                strip.alpha_composite(tb, (x0, (BAR - tb.height) // 2 + 2))
                x0 += tb.width + 12
            win.alpha_composite(fade_layer(strip, tab_a))
        blit(canvas, win, FX, wy, alpha=enter)
        return

    # 06：老板键
    hide = in_cubic(prog(t, T_BOSS + 0.05, T_BOSS + 0.35))
    sheet_a = prog(t, T_BOSS, T_BOSS + 0.25) * exit_a
    if sheet_a > 0:
        blit(canvas, spreadsheet(FW, FH), FX, FY, alpha=sheet_a)
        wa = out_back(prog(t, T_BOSS + 0.5, T_BOSS + 0.8)) * exit_a
        blit(canvas, pill("认真工作中 ✓", 40, (50, 110, 60), (222, 238, 218), 34, 18, border=(170, 205, 165)),
             FX, FY + 380, scale=max(wa, 0.01), alpha=clamp(wa))
    if hide < 1:
        tray = (W - 150, 1640)
        blit(canvas, compose_window(content), lerp(FX, tray[0], hide), lerp(wy, tray[1], hide),
             scale=lerp(1, 0.05, hide), alpha=1 - prog(hide, 0.85, 1))
    tray_a = prog(t, T_BOSS + 0.2, T_BOSS + 0.4) * exit_a
    if tray_a > 0:
        pulse = prog(t, T_BOSS + 0.3, T_BOSS + 0.9)
        blit(canvas, glow(220, RED, 0.6), W - 150, 1640, scale=lerp(0.4, 1.2, pulse), alpha=(1 - pulse) * tray_a)
        blit(canvas, jvideo_icon(72), W - 150, 1640, alpha=tray_a)
    kp = prog(t, T_BOSSSEG + 0.15, T_BOSSSEG + 0.45)
    pressed = T_BOSS <= t < T_BOSS + 0.3
    blit(canvas, keycap("老板键", pressed), W / 2, 1520 + (1 - out_back(kp)) * 120 + (6 if pressed else 0),
         alpha=min(1, kp * 3) * exit_a * (1 - prog(t, T_BOSS + 0.3, T_BOSS + 0.5)))


DETAILS = [
    ("pip", "小窗接着播", "翻别的页面也不中断"),
    ("theme", "深浅色自动切换", "白天一套，夜里一套"),
    ("resume", "回到上次的地方", "退出前在哪，下次就在哪"),
    ("keys", "常用操作有快捷键", "上下切换，左右快进"),
]


@functools.lru_cache(maxsize=None)
def detail_card(i):
    g, title, desc = DETAILS[i]
    w, h = 440, 330
    img = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    img.alpha_composite(solid(w, h, EDGE, 30))
    img.alpha_composite(solid(w - 4, h - 4, PANEL, 28), (2, 2))
    tile = solid(110, 110, mix(RED, PANEL, 0.75), 28).copy()
    tile.alpha_composite(glyph(g, 76, RED_HI), (17, 17))
    img.alpha_composite(tile, (36, 36))
    tt = text(title, 42, SHELL, "Bold")
    img.alpha_composite(tt, (28, 170))
    dd = text(desc, 30, SOFT, "Regular")
    img.alpha_composite(dd, (30, 240))
    return img


def scene_detail(canvas, t):
    if t < T_DETAIL - 0.05 or t > T_SIZE + 0.3:
        return
    a = prog(t, T_DETAIL, T_DETAIL + 0.25) * (1 - prog(t, T_SIZE - 0.2, T_SIZE + 0.05))
    blit(canvas, pill("还有", 32, SHELL, RED, 26, 12), W / 2, 260, alpha=a)
    blit(canvas, rich((("每天都", SHELL), ("用得上", RED_HI), ("的细节", SHELL)), 88), W / 2, 372, alpha=a)
    for i in range(4):
        r, c = divmod(i, 2)
        q = prog(t, T_DETAIL + 0.25 + i * 0.3, T_DETAIL + 0.6 + i * 0.3)
        if q <= 0:
            continue
        x = W / 2 + (c - 0.5) * 470
        y = 720 + r * 360
        blit(canvas, detail_card(i), x, y + (1 - out_cubic(q)) * 60, scale=lerp(0.92, 1, out_back(q)),
             alpha=min(1, q * 2) * a)


def scene_size(canvas, t):
    if t < T_SIZE or t > T_END + 0.3:
        return
    a_in = prog(t, T_SIZE + 0.08, T_SIZE + 0.33)
    a = a_in * (1 - prog(t, T_END - 0.15, T_END + 0.1))
    blit(canvas, text("整个安装包", 50, SOFT, "Medium"), W / 2, 560, alpha=a)
    n = int(round(25 * out_cubic(prog(t, T_SIZE + 0.1, T_SIZE + 0.7))))
    num = text(str(n), 300, SHELL, "Black")
    unit = text("MB", 120, RED_HI, "Black")
    gap = -30
    total = num.width + unit.width + gap
    sc = lerp(0.85, 1, out_back(a_in))
    blit(canvas, num, W / 2 - total / 2 + num.width / 2, 780, scale=sc, alpha=a)
    blit(canvas, unit, W / 2 + total / 2 - unit.width / 2, 830, scale=sc, alpha=a)
    blit(canvas, text("四个平台，都装在里面", 46, SHELL, "Medium"), W / 2, 975, alpha=a)
    tags = ["原生绘制，不是网页套壳", "调用系统硬件解码", "免费 · 开源"]
    for i, s in enumerate(tags):
        p = out_cubic(prog(t, T_SIZE + 0.55 + i * 0.18, T_SIZE + 0.85 + i * 0.18))
        blit(canvas, pill(s, 40, SHELL, PANEL2, 40, 22, border=EDGE), W / 2 - (1 - p) * 120, 1130 + i * 124,
             alpha=p * a)
    blit(canvas, text("Windows 安装包；macOS 版约 8 MB", 28, DIM, "Regular"), W / 2, 1520,
         alpha=a * prog(t, T_SIZE + 1.0, T_SIZE + 1.3))


def scene_end(canvas, t):
    if t < T_END - 0.05:
        return
    p = prog(t, T_END + 0.05, T_END + 0.55)
    blit(canvas, glow(1000, (130, 50, 35), 0.6), W / 2, 570, alpha=out_cubic(p) * 0.8)
    blit(canvas, jvideo_icon(300), W / 2, 570, scale=out_back(p, 2.0) if p < 1 else 1, alpha=min(1, p * 4))
    wm = out_cubic(prog(t, T_END + 0.25, T_END + 0.55))
    blit(canvas, text("Jvideo", 120, SHELL, "Black"), W / 2, 830 + (1 - wm) * 30, alpha=wm)
    sl = out_cubic(prog(t, T_END + 0.45, T_END + 0.75))
    blit(canvas, rich((("四个平台，", SHELL), ("一个窗口", RED_HI)), 76), W / 2, 960 + (1 - sl) * 30, alpha=sl)
    pl = out_cubic(prog(t, T_END + 0.7, T_END + 1.0))
    blit(canvas, pill("Windows · macOS · 免费开源", 38, SOFT, PANEL2, 36, 20, border=EDGE),
         W / 2, 1088 + (1 - pl) * 30, alpha=pl)
    ul = prog(t, T_END + 0.9, T_END + 1.25)
    blit(canvas, pill("jvideo.imfourj.cn", 50, SHELL, RED, 54, 28), W / 2, 1230,
         scale=out_back(ul) if ul < 1 else 1, alpha=min(1, ul * 3))
    dl = prog(t, T_END + 1.2, T_END + 1.5)
    blit(canvas, text("Jvideo 为第三方开源客户端，与各内容平台无关联", 26, DIM, "Regular"), W / 2, 1390, alpha=dl)
    blit(canvas, text("平台内容归各自权利人所有", 26, DIM, "Regular"), W / 2, 1430, alpha=dl)


def render_frame(t):
    canvas = background().copy()
    if t < T_F + 0.05:
        scene_pain(canvas, t)
    scene_features(canvas, t)
    scene_detail(canvas, t)
    scene_size(canvas, t)
    scene_end(canvas, t)
    return canvas.convert("RGB")


# ---------------------------------------------------------------- 声音

SR = 44100


def synth_audio(path: Path):
    n = int(SR * DURATION)
    buf = array.array("d", bytes(8 * n))
    rnd = random.Random(1)

    def add(t0, dur, fn, gain=1.0):
        i0 = int(t0 * SR)
        for k in range(int(dur * SR)):
            i = i0 + k
            if 0 <= i < n:
                buf[i] += gain * fn(k / SR)

    def pop(t0, f=880, gain=0.35):
        add(t0, 0.12, lambda x: math.sin(2 * math.pi * (f * x - f * 2.2 * x * x)) * math.exp(-x * 35), gain)

    def kick(t0, gain=0.8):
        add(t0, 0.35, lambda x: math.sin(2 * math.pi * (50 * x + 90 * (1 - math.exp(-x * 30)) / 30)) * math.exp(-x * 9), gain)

    def hat(t0, gain=0.12):
        add(t0, 0.05, lambda x: rnd.uniform(-1, 1) * math.exp(-x * 90), gain)

    def clap(t0, gain=0.25):
        add(t0, 0.15, lambda x: rnd.uniform(-1, 1) * math.exp(-x * 30), gain)

    def whoosh(t0, dur=0.5, gain=0.35, rise=True):
        state = [0.0]

        def fn(x):
            e = math.sin(math.pi * x / dur) ** 2
            cutoff = 0.02 + 0.25 * (x / dur if rise else 1 - x / dur)
            state[0] += cutoff * (rnd.uniform(-1, 1) - state[0])
            return state[0] * e * 3
        add(t0, dur, fn, gain)

    def tone(t0, dur, freqs, gain=0.08, attack=0.05, release=0.3):
        def fn(x):
            env = min(1, x / attack) * min(1, max(0, (dur - x) / release))
            return env * sum(math.sin(2 * math.pi * f * x) + 0.3 * math.sin(4 * math.pi * f * x) for f in freqs) / len(freqs)
        add(t0, dur, fn, gain)

    # 痛点：每开一个 App 一声「啵」，音高逐步升高，夹着心跳一样的低鼓
    for i, b in enumerate(BEATS1):
        pop(b, 660 * 2 ** (i * 3 / 12))
        kick(b, 0.45)
    tone(0, T_TIRED, [110, 164.8], 0.05, 0.6, 0.4)
    # 累不累：一记重音
    kick(T_TIRED, 1.0)
    tone(T_TIRED, T_SUCK - T_TIRED, [73.4, 87.3, 110], 0.09, 0.02, 0.6)
    # 吸入
    whoosh(T_SUCK - 0.05, 0.55, 0.45)
    pop(T_LOGO, 1320, 0.3)
    tone(T_LOGO, 0.9, [523.3, 659.3, 784], 0.07, 0.01, 0.8)

    for i in range(4):
        pop(T_INSIDE + i * 0.15, 784 * 2 ** (i * 2 / 12), 0.12)
    tone(T_LOGO + 0.9, T_F - T_LOGO - 0.9, [261.6, 329.6, 392], 0.04, 0.4, 0.3)

    # 进入主段：150 BPM 律动 + 和弦铺底 + 贝斯，每 4 拍一个段落
    chords = [[220, 261.6, 329.6], [174.6, 220, 261.6], [261.6, 329.6, 392], [196, 246.9, 293.7]]
    bass = [110, 87.3, 130.8, 98]
    t = T_F
    bar = 0
    while t < T_END - 0.01:
        ch = chords[bar % 4]
        tone(t, BEAT * 4, ch, 0.05, 0.06, 0.25)
        for k in range(4):
            bt = t + k * BEAT
            if bt >= T_END - 0.01:
                break
            kick(bt, 0.6)
            hat(bt + BEAT / 2)
            if k % 2 == 1:
                clap(bt, 0.18)
            bf = bass[bar % 4]
            add(bt, BEAT * 0.9, lambda x, f=bf: math.sin(2 * math.pi * f * x) * math.exp(-x * 3) * min(1, x / 0.01), 0.22)
        t += BEAT * 4
        bar += 1
    # 段落切换的提示音
    for s in T_MODES + [T_SEARCH, T_BOSSSEG, T_DETAIL, T_SIZE]:
        whoosh(s - 0.25, 0.35, 0.22)
    for i in range(2):
        hat(T_TYPE + i * 0.2, 0.25)
        pop(T_TYPE + i * 0.2, 2200, 0.08)
    for i in range(4):
        pop(T_RESULTS + i * 0.13, 990 + i * 110, 0.12)
    clap(T_BOSS, 0.35)
    whoosh(T_BOSS + 0.05, 0.35, 0.35, rise=False)
    pop(T_BOSS + 0.35, 1760, 0.15)
    for i in range(4):
        pop(T_DETAIL + 0.25 + i * 0.3, 880 * 2 ** (i * 3 / 12), 0.12)
    for i in range(3):
        pop(T_SIZE + 0.55 + i * 0.18, 880 * 2 ** (i * 4 / 12), 0.12)
    # 收尾和弦
    kick(T_END + 0.05, 0.9)
    tone(T_END + 0.05, DURATION - T_END - 0.05, [261.6, 329.6, 392, 523.3], 0.12, 0.02, 1.6)
    pop(T_END + 0.95, 1568, 0.15)

    peak = max(abs(v) for v in buf) or 1
    pcm = array.array("h", (int(math.tanh(v / peak * 1.4) / math.tanh(1.4) * 30000) for v in buf))
    with wave.open(str(path), "wb") as w:
        w.setnchannels(1)
        w.setsampwidth(2)
        w.setframerate(SR)
        w.writeframes(pcm.tobytes())


# ---------------------------------------------------------------- 主流程

def main():
    global FONT_PATH
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", default=str(OUT_DIR / "jvideo-douyin.mp4"))
    ap.add_argument("--fps", type=int, default=30)
    ap.add_argument("--font")
    ap.add_argument("--preview", help="只导出这些时间点的 PNG，例如 1,4,5.5")
    args = ap.parse_args()

    FONT_PATH = ensure_font(args.font)
    out = Path(args.out)
    out.parent.mkdir(parents=True, exist_ok=True)

    if args.preview:
        for s in args.preview.split(","):
            p = out.parent / f"preview-{float(s):05.2f}.png"
            render_frame(float(s)).save(p)
            print(p)
        return

    wav = out.with_suffix(".wav")
    synth_audio(wav)
    frames = int(DURATION * args.fps)
    cmd = [
        "ffmpeg", "-y", "-loglevel", "error",
        "-f", "rawvideo", "-pix_fmt", "rgb24", "-s", f"{W}x{H}", "-r", str(args.fps), "-i", "-",
        "-i", str(wav),
        "-c:v", "libx264", "-preset", "slow", "-crf", "17", "-pix_fmt", "yuv420p",
        "-profile:v", "high", "-movflags", "+faststart",
        "-af", "loudnorm=I=-14:TP=-1.5:LRA=11", "-c:a", "aac", "-b:a", "192k", "-ar", "48000",
        "-shortest", str(out),
    ]
    proc = subprocess.Popen(cmd, stdin=subprocess.PIPE)
    for f in range(frames):
        proc.stdin.write(render_frame(f / args.fps).tobytes())
        if f % 30 == 0:
            print(f"\r{f}/{frames}", end="", file=sys.stderr, flush=True)
    proc.stdin.close()
    if proc.wait() != 0:
        sys.exit("ffmpeg 失败")
    wav.unlink(missing_ok=True)
    print(f"\n{out}")


if __name__ == "__main__":
    main()
