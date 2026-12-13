"""为官网补字：assets/noto-sans-sc.woff2 只含页面固定文案用到的字，
而更新记录每次发版都会变。构建时找出页面缺的字，从完整的 Noto Sans SC
截取成 assets/noto-sans-sc-extra.woff2，并在 style.css 里用 unicode-range 接上。

首屏字体保持不变；需要 fonttools 和 brotli。
"""
import hashlib
import os
import re
import tempfile
import urllib.request
from pathlib import Path

# 固定到具体提交并校验摘要，避免上游变动影响发布
SOURCE_URL = (
    "https://raw.githubusercontent.com/google/fonts/"
    "2894aab31764f10f29c421bdfd2340d3b382d384/ofl/notosanssc/NotoSansSC%5Bwght%5D.ttf"
)
SOURCE_SHA256 = "a3041811a78c361b1de50f953c805e0244951c21c5bd412f7232ef0d899af0da"
BASE = "assets/noto-sans-sc.woff2"
EXTRA = "assets/noto-sans-sc-extra.woff2"

JS_STRING_RE = re.compile(r'"(?:\\.|[^"\\\n])*"|\'(?:\\.|[^\'\\\n])*\'|`(?:\\.|[^`\\])*`')


def visible_chars(site: Path) -> set[int]:
    page = (site / "index.html").read_text("utf-8")
    page = re.sub(r"<!--.*?-->|<(script|style)\b.*?</\1>|<[^>]+>", "", page, flags=re.S)
    scripts = "".join(
        "".join(JS_STRING_RE.findall(js.read_text("utf-8"))) for js in sorted(site.glob("*.js"))
    )
    return {ord(c) for c in page + scripts if ord(c) > 0x20}


def load_source() -> bytes:
    """完整字体约 17 MB；JVIDEO_SITE_FONT 可指定本地副本。"""
    local = os.environ.get("JVIDEO_SITE_FONT")
    if local:
        data = Path(local).read_bytes()
    else:
        for attempt in range(3):
            try:
                with urllib.request.urlopen(SOURCE_URL, timeout=60) as r:
                    data = r.read()
                break
            except OSError:
                if attempt == 2:
                    raise
    if hashlib.sha256(data).hexdigest() != SOURCE_SHA256:
        raise ValueError("源字体摘要不符")
    return data


def add_extra_font(site: Path) -> int:
    """返回补上的字数；页面不缺字时不生成文件。"""
    from fontTools import subset
    from fontTools.ttLib import TTFont

    missing = visible_chars(site) - set(TTFont(site / BASE).getBestCmap())
    if not missing:
        return 0

    with tempfile.TemporaryDirectory() as tmp:
        source = Path(tmp) / "source.ttf"
        source.write_bytes(load_source())
        font = TTFont(source, recalcTimestamp=False)  # 内容不变时文件也不变
        missing &= set(font.getBestCmap())  # 表情等字体本来就没有的字符交给系统
        if not missing:
            return 0
        subsetter = subset.Subsetter(subset.Options())
        subsetter.populate(unicodes=missing)
        subsetter.subset(font)
        font.flavor = "woff2"
        font.save(site / EXTRA)

    digest = hashlib.sha256((site / EXTRA).read_bytes()).hexdigest()[:12]
    ranges = ", ".join(f"U+{c:X}" for c in sorted(missing))
    with (site / "style.css").open("a", encoding="utf-8") as css:
        css.write(
            "\n/* 构建时生成：更新记录里基础字体没有的字 */\n"
            "@font-face {\n"
            '  font-family: "Noto Sans SC Site";\n'
            f'  src: url("{EXTRA}?v={digest}") format("woff2");\n'
            "  font-weight: 100 900;\n"
            "  font-display: swap;\n"
            f"  unicode-range: {ranges};\n"
            "}\n"
        )
    return len(missing)
