#!/usr/bin/env python3
"""渲染 Jvideo 60 秒竖版宣传片（真实界面 · B 版），分镜见 SCRIPT-60s.md / AUDIO-60s.md。

流程：
1. `go test ./internal/app -run TestPromoShots`（JV_PROMO_SHOT=dir）离屏渲染真实界面，
   视频画面和封面都是程序画的，没有任何第三方内容；
2. bmask.py 把界面里的平台名换成品类名、平台图标换成通用图标（B 版）；
3. 本脚本把这些截图放进竖屏，加镜头推拉、光标、按键提示和字幕，配临时合成 BGM。

用法：
    python3 promo/douyin/render60.py [--reshoot] [--preview 3,10,20] [--music bgm.wav] [--vo dir]
"""
from __future__ import annotations

import argparse
import array
import functools
import math
import random
import subprocess
import sys
import wave
from pathlib import Path

from PIL import Image, ImageChops, ImageDraw, ImageFilter

sys.path.insert(0, str(Path(__file__).resolve().parent))
import render as R  # noqa: E402  复用字体、文字、图形和缓动函数
import bmask  # noqa: E402

from render import (  # noqa: E402
    EDGE, NIGHT, PANEL, PANEL2, RED, RED_HI, SHELL, SOFT, DIM,
    blit, clamp, glow, in_cubic, in_out, jvideo_icon, keycap, lerp, mix, out_back, out_cubic, pill,
    prog, rich, rr_mask, solid, spreadsheet, text,
)

ROOT = Path(__file__).resolve().parents[2]
OUT = ROOT / "build.noindex" / "promo"
W, H = 1080, 1920
FPS = 30
DURATION = 60.0

# 竖屏里的「电脑窗口」：截图放在这里
PX, PY, PW, PH = 30, 560, 1020, 1040
ASPECT = PW / PH
SRC_SCALE = 2           # 截图是 2 倍
WIN_W, WIN_H = 1280, 800  # 窗口大小（DIP）

# 分镜切点（秒），与 SCRIPT-60s.md 一致
T = [0.0, 3.0, 6.5, 12.0, 16.5, 22.0, 27.0, 32.5, 38.5, 43.5, 48.5, 52.0, 56.0, 60.0]


# ---------------------------------------------------------------- 截图

SHOTS: Path
@functools.lru_cache(maxsize=None)
def shot(name):
    return Image.open(SHOTS / f"{name}.png").convert("RGB")


def full_rect():
    h = WIN_W / ASPECT
    return (0.0, (WIN_H - h) / 2, float(WIN_W), h)


def focus(x, y, w):
    """以 (x, y) 为中心、宽 w DIP 的镜头框。"""
    h = w / ASPECT
    return (x - w / 2, y - h / 2, float(w), h)


def view(img, rect):
    """按镜头框（DIP）从截图里取一块，铺满窗口区域。"""
    x, y, w, h = rect
    x0, y0 = int(x * SRC_SCALE), int(y * SRC_SCALE)
    cw, ch = max(1, int(w * SRC_SCALE)), max(1, int(h * SRC_SCALE))
    if x0 >= 0 and y0 >= 0 and x0 + cw <= img.width and y0 + ch <= img.height:
        region = img.crop((x0, y0, x0 + cw, y0 + ch))
    else:
        region = Image.new("RGB", (cw, ch), NIGHT)
        region.paste(img, (-x0, -y0))
    return region.resize((PW, PH), Image.BILINEAR if cw > PW * 1.6 else Image.LANCZOS)


def lerp_rect(a, b, k):
    return tuple(lerp(p, q, k) for p, q in zip(a, b))


def cam(t, keys):
    """keys = [(时间, 镜头框), ...]，相邻两帧之间缓动。"""
    if t <= keys[0][0]:
        return keys[0][1]
    for (t0, r0), (t1, r1) in zip(keys, keys[1:]):
        if t < t1:
            return lerp_rect(r0, r1, in_out(prog(t, t0, t1)))
    return keys[-1][1]


def to_screen(rect, dx, dy):
    x, y, w, h = rect
    return PX + (dx - x) / w * PW, PY + (dy - y) / h * PH


@functools.lru_cache(maxsize=None)
def panel_chrome():
    """窗口区域的外框和阴影。"""
    img = Image.new("RGBA", (PW + 80, PH + 80), (0, 0, 0, 0))
    sh = Image.new("L", (PW + 80, PH + 80), 0)
    ImageDraw.Draw(sh).rounded_rectangle((40, 50, PW + 40, PH + 50), 30, fill=150)
    sh = sh.filter(ImageFilter.GaussianBlur(22))
    shadow = Image.new("RGBA", sh.size, (0, 0, 0, 255))
    shadow.putalpha(sh)
    img.alpha_composite(shadow)
    return img


def put_panel(canvas, content, alpha=1.0, scale=1.0, cx=None, cy=None):
    """把窗口区域大小的画面以圆角窗口贴到画布上。"""
    cx = PX + PW / 2 if cx is None else cx
    cy = PY + PH / 2 if cy is None else cy
    tile = Image.new("RGBA", (PW + 4, PH + 4), (0, 0, 0, 0))
    tile.alpha_composite(solid(PW + 4, PH + 4, EDGE, 30))
    c = content.convert("RGBA")
    c.putalpha(rr_mask(PW, PH, 28))
    tile.alpha_composite(c, (2, 2))
    blit(canvas, panel_chrome(), cx, cy + 6, scale=scale, alpha=alpha * 0.9)
    blit(canvas, tile, cx, cy, scale=scale, alpha=alpha)


def blend(a, b, k):
    if k <= 0:
        return a
    if k >= 1:
        return b
    return Image.blend(a, b, k)


# ---------------------------------------------------------------- 叠加元素

@functools.lru_cache(maxsize=None)
def cursor_sprite():
    s = 3
    img = Image.new("RGBA", (40 * s, 52 * s), (0, 0, 0, 0))
    d = ImageDraw.Draw(img)
    pts = [(4, 2), (4, 40), (13, 31), (20, 47), (27, 44), (20, 29), (33, 29)]
    d.polygon([(x * s, y * s) for x, y in pts], fill=(255, 255, 255, 255), outline=(0, 0, 0, 255))
    d.line([(x * s, y * s) for x, y in pts + [pts[0]]], fill=(0, 0, 0, 255), width=2 * s)
    return img.resize((40, 52), Image.LANCZOS)


def draw_cursor(canvas, x, y, click_k=None):
    if click_k is not None and 0 <= click_k <= 1:
        blit(canvas, glow(160, RED_HI, 1.4), x, y, scale=lerp(0.3, 1.0, out_cubic(click_k)), alpha=(1 - click_k) * 0.9)
    blit(canvas, cursor_sprite(), x + 16, y + 22)


@functools.lru_cache(maxsize=None)
def small_key(label):
    f_size = 46
    t = text(label, f_size, SHELL, "Bold")
    w = max(120, t.width + 40)
    h = 112
    img = Image.new("RGBA", (w, h + 14), (0, 0, 0, 0))
    img.alpha_composite(solid(w, h, (10, 9, 8), 24), (0, 14))
    img.alpha_composite(R.gradient(w, h - 6, (82, 75, 67), (50, 46, 41), 24), (0, 0))
    img.alpha_composite(t, ((w - t.width) // 2, (h - 6 - t.height) // 2))
    return img


def key_hint(canvas, label, t, t0, dur=1.0, x=W / 2, y=1700, note=None):
    a = prog(t, t0, t0 + 0.15) * (1 - prog(t, t0 + dur - 0.2, t0 + dur))
    if a <= 0:
        return
    press = 3 if t0 + 0.12 < t < t0 + 0.3 else 0
    blit(canvas, small_key(label), x, y + press + (1 - out_back(prog(t, t0, t0 + 0.25))) * 40, alpha=a)
    if note:
        blit(canvas, text(note, 34, SOFT, "Medium"), x, y + 96, alpha=a)


def headline(canvas, t, t0, t1, num, head, sub, tags=None):
    """顶部字幕：编号小标签 + 大标题 + 副标题。"""
    a = out_cubic(prog(t, t0 + 0.05, t0 + 0.35)) * (1 - prog(t, t1 - 0.2, t1))
    if a <= 0:
        return
    dy = (1 - a) * 30
    y = 250
    if num:
        blit(canvas, pill(num, 30, SHELL, RED, 24, 12), W / 2, y + dy, alpha=a)
        y += 100
    else:
        y += 60
    blit(canvas, rich(head, 80), W / 2, y + dy, alpha=a)
    if sub:
        blit(canvas, text(sub, 36, SOFT, "Medium"), W / 2, y + 92 + dy, alpha=a)
    if tags:
        widths = [pill(s, 30, SHELL, PANEL2, 26, 14, border=EDGE).width for s in tags]
        gap = 16
        total = sum(widths) + gap * (len(tags) - 1)
        x = W / 2 - total / 2
        for i, (s, w_) in enumerate(zip(tags, widths)):
            k = out_cubic(prog(t, t0 + 0.5 + i * 0.25, t0 + 0.8 + i * 0.25)) * a
            blit(canvas, pill(s, 30, SHELL, PANEL2, 26, 14, border=EDGE), x + w_ / 2, y + 160 + (1 - k) * 20, alpha=k)
            x += w_ + gap


# ---------------------------------------------------------------- 背景

@functools.lru_cache(maxsize=None)
def background():
    bg = Image.new("RGBA", (W, H), NIGHT + (255,))
    bg.alpha_composite(glow(1700, (95, 42, 30), 0.55), (W // 2 - 850, -700))
    bg.alpha_composite(glow(1500, (60, 40, 30), 0.35), (W // 2 - 750, H - 700))
    return bg


# ---------------------------------------------------------------- 分镜

FEED = "dy-feed"
FULL = focus(640, 400, 1100)
MODAL = focus(640, 420, 760)  # 设置弹窗整块


def s01_pain(canvas, t):
    """痛点：四个窗口乱叠。"""
    names = ["dy-feed", "hg-discover", "bili-home", "ne-discover"]
    pos = [(330, 820), (700, 960), (380, 1150), (720, 1300)]
    shake = prog(t, 1.9, 2.1)
    rnd = random.Random(int(t * 30))
    collapse = in_cubic(prog(t, T[1], T[1] + 0.45))
    for i, n in enumerate(names):
        b = 0.15 + i * 0.42
        if t < b:
            continue
        p = prog(t, b, b + 0.3)
        win = small_window(n)
        x, y = pos[i]
        x += rnd.uniform(-10, 10) * shake
        y += rnd.uniform(-6, 6) * shake
        sc = lerp(0.6, 1, out_back(p)) if p < 1 else 1
        if collapse > 0:
            x, y = lerp(x, W / 2, collapse), lerp(y, PY + PH / 2, collapse)
            sc *= lerp(1, 0.4, collapse)
        blit(canvas, win, x, y, scale=sc, alpha=min(1, p * 3) * (1 - collapse), rot=rnd.uniform(-1.2, 1.2) * shake)
    a = prog(t, 0.0, 0.25) * (1 - prog(t, T[1] - 0.15, T[1]))
    blit(canvas, text("电脑刷视频、追剧、看番、听歌", 50, SOFT, "Medium"), W / 2, 300, alpha=a)
    k = prog(t, 1.85, 2.1)
    blit(canvas, rich((("你开了", SHELL), ("几个软件", RED_HI), ("？", SHELL)), 96), W / 2, 420,
         scale=lerp(1.3, 1, out_cubic(k)), alpha=k * a)


@functools.lru_cache(maxsize=None)
def small_window(name):
    img = shot(name).resize((560, 350), Image.LANCZOS).filter(ImageFilter.GaussianBlur(1.2)).convert("RGBA")
    img.putalpha(rr_mask(560, 350, 16))
    frame = Image.new("RGBA", (564, 354), (0, 0, 0, 0))
    frame.alpha_composite(solid(564, 354, EDGE, 18))
    frame.alpha_composite(img, (2, 2))
    return frame


def s02_one_window(canvas, t):
    t0 = T[1]
    menu_at = t0 + 1.8
    r = cam(t, [(t0, FULL), (menu_at - 0.2, FULL), (menu_at + 0.4, focus(240, 150, 560))])
    img = view(blend(shot(FEED), shot("menu"), prog(t, menu_at, menu_at + 0.12)), r)
    pa = out_cubic(prog(t, t0 + 0.2, t0 + 0.7))
    put_panel(canvas, img, alpha=pa, scale=lerp(0.85, 1, pa))
    # 光标移到左上角的模式按钮并点击
    if t > t0 + 0.7:
        start = to_screen(r, 700, 420)
        end = to_screen(r, 175, 28)
        k = in_out(prog(t, t0 + 0.8, menu_at - 0.05))
        x, y = lerp(start[0], end[0], k), lerp(start[1], end[1], k)
        if t > menu_at + 0.4:
            x, y = to_screen(r, 175, 28)
        draw_cursor(canvas, x, y, prog(t, menu_at - 0.05, menu_at + 0.4))
    headline(canvas, t, t0, T[2], None, (("四个平台，装进", SHELL), ("一个窗口", RED_HI)),
             "短视频 · 短剧 · 番剧 · 音乐")


def s03_video(canvas, t):
    t0 = T[2]
    nxt = t0 + 1.6
    r = cam(t, [(t0, FULL), (t0 + 0.7, focus(650, 390, 800))])
    frames = [f"dy-next-{i:02d}" for i in range(12)]
    if t < nxt:
        img = shot(FEED)
    elif t < nxt + 0.4:
        img = shot(frames[min(11, int((t - nxt) / 0.4 * 12))])
    else:
        img = shot("dy-feed-2")
    put_panel(canvas, view(img, r))
    key_hint(canvas, "↓", t, nxt - 0.25, 1.1, note="切到下一条")
    key_hint(canvas, "→  长按", t, t0 + 3.0, 1.1, note="两倍速播放")
    key_hint(canvas, "V", t, t0 + 4.3, 1.1, note="缩成小竖屏，停在屏幕一侧")
    headline(canvas, t, t0, T[3], "01", (("短视频 · ", SHELL), ("大屏顺滑刷", RED_HI)),
             "↓ 切下一条 · 长按 → 两倍速 · V 一键小竖屏")


def s04_drama(canvas, t):
    t0 = T[3]
    hist = t0 + 2.6
    if t < hist:
        r = cam(t, [(t0, FULL), (t0 + 2.4, focus(640, 330, 1000))])
        img = view(shot("hg-discover"), r)
    else:
        r = cam(t, [(hist, focus(620, 330, 660)), (T[4], focus(760, 260, 520))])
        img = view(shot("history"), r)
        img = blend(view(shot("hg-discover"), focus(640, 330, 1000)), img, prog(t, hist, hist + 0.25))
    put_panel(canvas, img)
    headline(canvas, t, t0, T[4], "02", (("免费短剧 · ", SHELL), ("不登录直接看", RED_HI)),
             "短剧漫剧随点随看，追到第几集自动记")


def s05_bili(canvas, t):
    t0 = T[4]
    dm = t0 + 2.6
    if t < dm:
        r = cam(t, [(t0, FULL), (t0 + 2.4, focus(560, 300, 980))])
        img = view(shot("bili-home"), r)
    else:
        r = cam(t, [(dm, MODAL), (dm + 0.8, focus(690, 400, 560)), (T[5], focus(690, 400, 520))])
        img = blend(view(shot("bili-home"), focus(560, 300, 980)), view(shot("set-danmaku"), r), prog(t, dm, dm + 0.25))
    put_panel(canvas, img)
    if t > dm + 0.6:
        x, y = to_screen(r, 880, 376)
        draw_cursor(canvas, x, y, prog(t, dm + 1.0, dm + 1.4))
    headline(canvas, t, t0, T[5], "03", (("番剧长视频 · ", SHELL), ("弹幕小窗都在", RED_HI)),
             "合并刷屏弹幕 · 逛别页自动小窗接着播")


def s06_music(canvas, t):
    t0 = T[5]
    r = cam(t, [(t0, FULL), (t0 + 0.9, focus(370, 300, 680)), (T[6], focus(400, 280, 620))])
    seq = [t0, t0 + 1.4, t0 + 2.6, t0 + 3.8]
    i = max(k for k, s in enumerate(seq) if t >= s - 0.001)
    img = shot(f"ne-lyrics-{i}")
    if i > 0:
        img = blend(shot(f"ne-lyrics-{i - 1}"), img, prog(t, seq[i], seq[i] + 0.3))
    put_panel(canvas, view(img, r))
    headline(canvas, t, t0, T[6], "04", (("在线音乐 · ", SHELL), ("双语歌词实时亮", RED_HI)),
             "唱到哪句亮哪句 · 队列音质随时切")


def s07_search(canvas, t):
    t0 = T[6]
    go = t0 + 1.7
    if t < go:
        r = cam(t, [(t0, FULL), (t0 + 0.6, focus(640, 160, 760))])
        img = shot(FEED) if t < t0 + 0.6 else shot("search-type-0" if t < t0 + 1.0 else "search-type-1")
        img = view(img, r)
    else:
        r = cam(t, [(go, FULL), (go + 1.4, focus(450, 330, 700)), (T[7], focus(460, 340, 640))])
        img = blend(view(shot("search-type-1"), focus(640, 160, 760)), view(shot("search-all"), r), prog(t, go, go + 0.25))
    put_panel(canvas, img)
    if t0 + 0.4 < t < go + 0.3:
        x, y = to_screen(r, 880, 28)
        draw_cursor(canvas, x, y, prog(t, go - 0.2, go + 0.2))
    headline(canvas, t, t0, T[7], None, (("搜一次，", SHELL), ("全平台一起找", RED_HI)),
             "结果自动分好组 · 观看历史统一汇总")


def s08_boss(canvas, t):
    t0 = T[7]
    press1, press2 = t0 + 1.8, t0 + 4.4
    # 桌面上的表格
    sheet = spreadsheet(PW, PH)
    sa = prog(t, t0, t0 + 0.3)
    blit(canvas, sheet, PX + PW / 2, PY + PH / 2, alpha=sa)
    hide = in_cubic(prog(t, press1 + 0.05, press1 + 0.35)) * (1 - out_cubic(prog(t, press2 + 0.05, press2 + 0.4)))
    tray = (PX + PW - 40, PY + PH + 60)
    if hide < 0.98:
        img = view(shot(FEED), focus(640, 400, 1100))
        cx = lerp(PX + PW / 2, tray[0], hide)
        cy = lerp(PY + PH / 2 + 40, tray[1], hide)
        put_panel(canvas, img.resize((int(PW * 0.86), int(PH * 0.86))).resize((PW, PH)), scale=lerp(0.86, 0.04, hide),
                  cx=cx, cy=cy, alpha=1 - prog(hide, 0.85, 1))
    # 托盘图标
    ta = prog(t, press1 + 0.25, press1 + 0.4) * (1 - prog(t, press2, press2 + 0.2))
    if ta > 0:
        pulse = prog(t, press1 + 0.3, press1 + 0.9)
        blit(canvas, glow(200, RED, 0.6), tray[0], tray[1], scale=lerp(0.4, 1.2, pulse), alpha=(1 - pulse) * ta)
        blit(canvas, jvideo_icon(64), tray[0], tray[1], alpha=ta)
        wa = out_back(prog(t, press1 + 0.5, press1 + 0.8)) * (1 - prog(t, press2 - 0.2, press2))
        blit(canvas, pill("认真工作中 ✓", 40, (50, 110, 60), (222, 238, 218), 34, 18, border=(170, 205, 165)),
             W / 2, PY + PH - 90, scale=max(wa, 0.01), alpha=clamp(wa))
    for p in (press1, press2):
        pressed = p <= t < p + 0.25
        a = prog(t, p - 0.5, p - 0.35) * (1 - prog(t, p + 0.5, p + 0.7))
        blit(canvas, keycap("老板键", pressed), W / 2, 1730 + (5 if pressed else 0), alpha=a)
    headline(canvas, t, t0, T[8], None, (("全局老板键，", SHELL), ("一键隐身", RED_HI)),
             "按下立刻暂停、收进托盘，再按就回来")


def s09_theme(canvas, t):
    t0 = T[8]
    flip = t0 + 0.8
    keys_at = t0 + 2.7
    if t < keys_at:
        r = cam(t, [(t0, focus(640, 300, 1100))])
        dark, light = view(shot("hg-discover"), r), view(shot("hg-discover-light"), r)
        k = out_cubic(prog(t, flip, flip + 0.6))
        if 0 < k < 1:
            # 从右上角的设置按钮处径向展开
            ox, oy = to_screen(r, 1246, 27)
            ox, oy = ox - PX, oy - PY
            rad = k * math.hypot(PW, PH) * 1.05
            m = Image.new("L", (PW, PH), 0)
            ImageDraw.Draw(m).ellipse((ox - rad, oy - rad, ox + rad, oy + rad), fill=255)
            img = Image.composite(light, dark, m.filter(ImageFilter.GaussianBlur(10)))
        else:
            img = light if k >= 1 else dark
    else:
        r = cam(t, [(keys_at, MODAL), (T[9], focus(700, 430, 600))])
        img = blend(view(shot("hg-discover-light"), focus(640, 300, 1100)), view(shot("set-keys"), r),
                    prog(t, keys_at, keys_at + 0.25))
    put_panel(canvas, img)
    key_hint(canvas, "?", t, keys_at - 0.3, 1.0, note="快捷键列表")
    headline(canvas, t, t0, T[9], None, (("深浅色随心切 · ", SHELL), ("全程键盘流", RED_HI)),
             "跟随系统换外观 · 常用操作都能改快捷键")


def s10_native(canvas, t):
    t0 = T[9]
    r = cam(t, [(t0, MODAL), (t0 + 1.2, focus(710, 420, 600)), (T[10], focus(710, 420, 570))])
    put_panel(canvas, view(shot("set-modules"), r))
    headline(canvas, t, t0, T[10], None, (("原生绘制，", SHELL), ("所以轻", RED_HI)), None,
             tags=["Win 约 25 MB · Mac 约 8 MB", "无 Electron", "系统硬件解码"])


def s11_update(canvas, t):
    t0 = T[10]
    r = cam(t, [(t0, MODAL), (t0 + 1.0, focus(700, 400, 600))])
    put_panel(canvas, view(shot("set-update"), r))
    headline(canvas, t, t0, T[11], None, (("应用内更新 · ", SHELL), ("免费开源", RED_HI)),
             "Apache-2.0 协议 · 支持 Windows 与 macOS")


def s12_platforms(canvas, t):
    t0 = T[11]
    r = cam(t, [(t0, focus(640, 400, 1150)), (T[12], FULL)])
    put_panel(canvas, view(shot("dy-feed-2"), r))
    for i, (lab, x) in enumerate((("Windows 10 / 11", W / 2 - 200), ("macOS", W / 2 + 200))):
        k = out_back(prog(t, t0 + 0.4 + i * 0.25, t0 + 0.75 + i * 0.25))
        blit(canvas, pill(lab, 40, SHELL, PANEL2, 40, 22, border=EDGE), x, 1700, scale=max(k, 0.01), alpha=clamp(k))
    headline(canvas, t, t0, T[12], None, (("免费开源 · ", SHELL), ("双端原生", RED_HI)),
             "Windows 和 Mac 都能直接装")


def s13_end(canvas, t):
    t0 = T[12]
    p = prog(t, t0 + 0.05, t0 + 0.5)
    blit(canvas, glow(1000, (130, 50, 35), 0.6), W / 2, 640, alpha=out_cubic(p) * 0.8)
    blit(canvas, jvideo_icon(280), W / 2, 640, scale=out_back(p, 2.0) if p < 1 else 1, alpha=min(1, p * 4))
    wm = out_cubic(prog(t, t0 + 0.25, t0 + 0.55))
    blit(canvas, text("Jvideo", 116, SHELL, "Black"), W / 2, 890 + (1 - wm) * 30, alpha=wm)
    sl = out_cubic(prog(t, t0 + 0.45, t0 + 0.75))
    blit(canvas, rich((("四个平台，", SHELL), ("一个窗口", RED_HI)), 74), W / 2, 1015 + (1 - sl) * 30, alpha=sl)
    pl = out_cubic(prog(t, t0 + 0.7, t0 + 1.0))
    blit(canvas, pill("免费 · Apache-2.0 开源", 38, SOFT, PANEL2, 36, 20, border=EDGE), W / 2, 1140 + (1 - pl) * 30, alpha=pl)
    q = prog(t, t0 + 1.0, t0 + 1.3)
    blit(canvas, text("你平时电脑上开几个视频软件？评论区聊聊", 36, SHELL, "Medium"), W / 2, 1260, alpha=q)
    dl = prog(t, t0 + 1.1, t0 + 1.4)
    blit(canvas, text("第三方个人开源客户端，与各平台无关联", 26, DIM, "Regular"), W / 2, 1420, alpha=dl)
    blit(canvas, text("演示内容均为自制示意，平台内容归各自权利人所有", 26, DIM, "Regular"), W / 2, 1460, alpha=dl)


SCENES = [s01_pain, s02_one_window, s03_video, s04_drama, s05_bili, s06_music, s07_search,
          s08_boss, s09_theme, s10_native, s11_update, s12_platforms, s13_end]


def render_frame(t):
    canvas = background().copy()
    i = max(k for k, s in enumerate(T[:-1]) if t >= s)
    SCENES[i](canvas, t)
    return canvas.convert("RGB")


# ---------------------------------------------------------------- 声音（临时合成 BGM）

SR = 32000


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

    def kick(t0, g=0.7):
        add(t0, 0.3, lambda x: math.sin(2 * math.pi * (50 * x + 3 * (1 - math.exp(-x * 30)))) * math.exp(-x * 9), g)

    def hat(t0, g=0.08):
        add(t0, 0.04, lambda x: rnd.uniform(-1, 1) * math.exp(-x * 100), g)

    def clap(t0, g=0.16):
        add(t0, 0.12, lambda x: rnd.uniform(-1, 1) * math.exp(-x * 32), g)

    def pop(t0, f=880, g=0.2):
        add(t0, 0.1, lambda x: math.sin(2 * math.pi * (f * x - f * 2.2 * x * x)) * math.exp(-x * 35), g)

    def tone(t0, dur, freqs, g=0.06, att=0.05, rel=0.3):
        def fn(x):
            env = min(1, x / att) * min(1, max(0, (dur - x) / rel))
            return env * sum(math.sin(2 * math.pi * f * x) + 0.25 * math.sin(4 * math.pi * f * x) for f in freqs) / len(freqs)
        add(t0, dur, fn, g)

    def arp(t0, dur, freqs, g=0.05):
        step = 0.125
        k = 0
        while k * step < dur:
            f = freqs[k % len(freqs)] * 2
            add(t0 + k * step, 0.12, lambda x, f=f: math.sin(2 * math.pi * f * x) * math.exp(-x * 22), g)
            k += 1

    beat = 0.5
    # 0–3s：点击声 + 低音脉冲
    for i in range(6):
        hat(i * beat, 0.12)
        add(i * beat, 0.4, lambda x: math.sin(2 * math.pi * 55 * x) * math.exp(-x * 6), 0.25)
    for i in range(4):
        pop(0.15 + i * 0.42, 660 * 2 ** (i * 3 / 12), 0.18)
    chords = [[220, 261.6, 329.6], [174.6, 220, 261.6], [261.6, 329.6, 392], [196, 246.9, 293.7]]
    bass = [110, 87.3, 130.8, 98]
    stop0, stop1 = T[7] + 1.8, T[7] + 2.3  # 老板键：停半拍
    t, bar = T[1], 0
    while t < T[11] - 0.01:
        ch = chords[bar % 4]
        hi = t >= T[8]
        tone(t, beat * 4, ch, 0.05, 0.06, 0.25)
        arp(t, beat * 4, ch, 0.035 if not hi else 0.05)
        for k in range(4):
            bt = t + k * beat
            if stop0 <= bt < stop1 or bt >= T[11]:
                continue
            kick(bt, 0.6)
            hat(bt + beat / 2)
            if k % 2 == 1:
                clap(bt, 0.2 if hi else 0.15)
            add(bt, beat * 0.9, lambda x, f=bass[bar % 4]: math.sin(2 * math.pi * f * x) * math.exp(-x * 3) * min(1, x / 0.01), 0.2)
        t += beat * 4
        bar += 1
    # 收尾：和弦 + 琶音
    tone(T[11], 4, [261.6, 329.6, 392], 0.06, 0.1, 1.0)
    arp(T[11], 4, [261.6, 329.6, 392], 0.03)
    tone(T[12], DURATION - T[12], [261.6, 329.6, 392, 523.3], 0.1, 0.02, 2.0)
    # 音效
    for s in T[1:12]:
        add(s - 0.2, 0.3, lambda x: rnd.uniform(-1, 1) * math.sin(math.pi * x / 0.3) ** 2, 0.06)
    for c in (T[1] + 1.8, T[6] + 1.7):
        pop(c, 1500, 0.15)
    for c in (T[2] + 1.35, T[2] + 3.0, T[2] + 4.3, T[8] + 2.4):
        pop(c, 1900, 0.1)
    clap(T[7] + 1.8, 0.3)
    clap(T[7] + 4.4, 0.25)
    peak = max(abs(v) for v in buf) or 1
    pcm = array.array("h", (int(math.tanh(v / peak * 1.3) / math.tanh(1.3) * 30000) for v in buf))
    with wave.open(str(path), "wb") as w:
        w.setnchannels(1)
        w.setsampwidth(2)
        w.setframerate(SR)
        w.writeframes(pcm.tobytes())


# ---------------------------------------------------------------- 主流程

def main():
    global SHOTS
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", default=str(OUT / "jvideo-douyin-60s.mp4"))
    ap.add_argument("--font")
    ap.add_argument("--reshoot", action="store_true", help="重新离屏渲染真实界面并脱敏")
    ap.add_argument("--preview", help="只导出这些时间点的 PNG")
    ap.add_argument("--music", help="替换临时 BGM 的音乐文件")
    ap.add_argument("--shots", help="直接用这个目录里已脱敏的截图")
    args = ap.parse_args()

    R.FONT_PATH = R.ensure_font(args.font)
    raw, masked = OUT / "shots-raw", OUT / "shots-b"
    if args.shots:
        masked = Path(args.shots)
    elif args.reshoot or not (masked / "dy-feed.png").exists():
        raw.mkdir(parents=True, exist_ok=True)
        subprocess.run(["go", "test", "./internal/app", "-run", "TestPromoShots", "-count=1"], cwd=ROOT, check=True,
                       env={**__import__("os").environ, "JV_PROMO_SHOT": str(raw)}, stdout=subprocess.DEVNULL)
        for p in sorted(raw.glob("*.png")):
            bmask.mask_shot(p, R.FONT_PATH, masked / p.name)
    SHOTS = masked
    out = Path(args.out)
    out.parent.mkdir(parents=True, exist_ok=True)

    if args.preview:
        for s in args.preview.split(","):
            p = out.parent / f"preview60-{float(s):05.2f}.png"
            render_frame(float(s)).save(p)
            print(p)
        return

    wav = out.with_suffix(".wav")
    synth_audio(wav)
    audio = args.music or str(wav)
    frames = int(DURATION * FPS)
    cmd = ["ffmpeg", "-y", "-loglevel", "error",
           "-f", "rawvideo", "-pix_fmt", "rgb24", "-s", f"{W}x{H}", "-r", str(FPS), "-i", "-",
           "-i", audio,
           "-c:v", "libx264", "-preset", "medium", "-crf", "18", "-pix_fmt", "yuv420p", "-movflags", "+faststart",
           "-af", "loudnorm=I=-14:TP=-1.5:LRA=11", "-c:a", "aac", "-b:a", "192k", "-ar", "48000",
           "-t", str(DURATION), str(out)]
    proc = subprocess.Popen(cmd, stdin=subprocess.PIPE)
    for f in range(frames):
        proc.stdin.write(render_frame(f / FPS).tobytes())
        if f % 60 == 0:
            print(f"\r{f}/{frames}", end="", file=sys.stderr, flush=True)
    proc.stdin.close()
    if proc.wait() != 0:
        sys.exit("ffmpeg 失败")
    wav.unlink(missing_ok=True)
    print(f"\n{out}")


if __name__ == "__main__":
    main()
