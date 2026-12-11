#!/usr/bin/env python3
"""上游雷达：盯 margbug01/MyDouyin 的提交、Issue、依赖版本和红果热配置，
把与 Jvideo 相关的变化汇总到本仓库一个常驻 Issue（标签 upstream-radar）。

  GITHUB_TOKEN=... GITHUB_REPOSITORY=deepfry666/jvideo python3 scripts/upstream_radar.py
  python3 scripts/upstream_radar.py --dry-run     # 本地预览，不写 Issue（token 取自 gh auth token）

只用标准库。可选环境变量 T3_RADAR_WEBHOOK：出现新的 P0 时 POST 一份 JSON 过去。
"""
from __future__ import annotations

import base64
import datetime as dt
import json
import os
import re
import subprocess
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path

API = "https://api.github.com"
UPSTREAM = "margbug01/MyDouyin"
# Jvideo 于 2026-12-03 11:38 从这个上游提交拷出（fix(hg): 红果搜索结果不再出现空白卡片）。
BASELINE_SHA = "fe89f6b6030024cdadaa5be97df80e4978d5a65e"
HG_CONFIG_URL = "https://dl.imclawd.tech/mydouyin/hg-playback.json"
LABEL = "upstream-radar"
ISSUE_TITLE = "上游同步雷达（MyDouyin）"
DEPS = {
    "openhongguo": ("github.com/beilunyang/openhongguo", "P0"),
    "mygo": ("github.com/egoist/mygo", "P1"),
}

SKIP_TYPES = {"docs", "test", "tests", "ci", "style", "chore", "build", "release", "revert"}
EXCLUDED_SCOPES = {
    "yt", "youtube", "tiktok", "tk", "tv", "tvbox", "mytv", "android", "android-tv",
    "companion", "rr", "netproxy", "progress", "bench", "benchmark", "linux", "tools",
}
IGNORED_PREFIXES = (
    "internal/yt/", "internal/tiktok/", "internal/tvbox/", "internal/companion/",
    "internal/rr/", "internal/netproxy/", "internal/core/", "android/", "tv/",
    "docs/", "website/", "testdata/", ".github/", "scripts/", "locales/",
)
IGNORED_FILES = ("CHANGELOG.md", "PROGRESS.md", "PERFORMANCE.md", "README.md", "AGENTS.md", "mygo.json", "go.sum")
CORE_PREFIXES = ("internal/dy/", "internal/hg/", "internal/sign/", "internal/bili/", "internal/media/", "internal/hub/", "internal/fq/")
URGENT = re.compile(
    r"签名|a_?bogus|x-medusa|medusa|风控|拒播|失效|无法播放|播放失败|播不了|放不出|打不开|"
    r"-?412|校验失败|登录失效|验证码|只有声音|不出画|黑屏|白屏",
    re.I,
)
BREAK_ISSUE = re.compile(
    r"播放失败|播不了|无法播放|不能播放|失效|打不开|加载失败|加载不出|刷不出|登录不了|无法登录|登录失败|"
    r"报错|白屏|黑屏|没有画面|不出画|只有声音|卡住|412|风控|验证码|闪退|崩溃",
    re.I,
)
# 标题只讲 Jvideo 没有的平台时跳过（除非同时提到抖音/红果/B 站）
OFFTOPIC_COMMIT = re.compile(r"youtube|sabr|mytv|tiktok|linux|gstreamer|va-api|nvdec|android|电视|客厅", re.I)
OURS_COMMIT = re.compile(r"抖音|红果|b ?站|哔哩|douyin|hongguo|\bhg\b|bili|弹幕|danmaku|番茄|fanqie|\bfq\b", re.I)
OFFTOPIC_ISSUE = re.compile(r"tiktok|youtube|油管|mytv|tvbox|电视|安卓|android|投屏", re.I)
CONVENTIONAL = re.compile(r"^(\w+)(?:\(([^)]*)\))?!?\s*[:：]\s*(.+)$")
LINE = re.compile(r"^- \[( |x|X)\] (.*) <!-- id:(\S+) sec:(\S+) -->$")
SECTIONS = [
    ("P0", "🚨 P0 立即处理（签名 / 协议 / 播放失效 / 红果依赖）"),
    ("P1", "🔧 P1 修复（建议同步）"),
    ("P2", "✨ P2 新功能与优化（按需挑选）"),
    ("WARN", "👀 上游 Issue 预警（平台可能改了接口，上游正在处理）"),
]
DONE_KEEP = 80


class GitHub:
    def __init__(self, token: str):
        self.token = token
        self.calls = 0

    def request(self, method: str, path: str, body=None, raw: bool = False, ok404: bool = False):
        url = path if path.startswith("http") else API + path
        data = json.dumps(body).encode() if body is not None else None
        req = urllib.request.Request(url, data=data, method=method)
        req.add_header("Authorization", f"Bearer {self.token}")
        req.add_header("Accept", "application/vnd.github.raw" if raw else "application/vnd.github+json")
        req.add_header("X-GitHub-Api-Version", "2022-11-28")
        req.add_header("User-Agent", "jvideo-upstream-radar")
        if data is not None:
            req.add_header("Content-Type", "application/json")
        for attempt in range(4):
            self.calls += 1
            try:
                with urllib.request.urlopen(req, timeout=30) as resp:
                    payload = resp.read()
                break
            except urllib.error.HTTPError as e:
                if ok404 and e.code in (404, 422):
                    return None
                if e.code >= 500 and attempt < 3:
                    time.sleep(2 ** attempt)
                    continue
                raise SystemExit(f"GitHub API {method} {path} 失败: HTTP {e.code} {e.read()[:300]!r}")
            except (urllib.error.URLError, TimeoutError, ConnectionError) as e:
                if attempt == 3:
                    raise SystemExit(f"GitHub API {method} {path} 网络失败: {e}")
                time.sleep(2 ** attempt)
        if raw:
            return payload.decode()
        return json.loads(payload) if payload else None

    def get(self, path: str, **kw):
        return self.request("GET", path, **kw)


def short(sha: str) -> str:
    return sha[:7]


def parse_subject(subject: str):
    m = CONVENTIONAL.match(subject)
    if not m:
        return "", set(), subject
    scopes = {s.strip().lower() for s in re.split(r"[,/\s]+", m.group(2) or "") if s.strip()}
    return m.group(1).lower(), scopes, m.group(3)


def modules_for(files: list[str], scopes: set[str]) -> list[str]:
    tags = []
    joined = " ".join(files) + " " + " ".join(scopes)
    rules = [
        ("抖音", r"internal/dy/|internal/sign/(?!fq/)|internal/app/dy|\bdouyin\b|\bdy\b|\bsign\b|\balbum\b|\bshare\b|\bsave\b"),
        ("红果", r"internal/hg/|internal/app/hg|\bhongguo\b|\bhg\b"),
        ("B站", r"internal/bili/|internal/app/bili|\bbili\b|\bbilibili\b"),
        ("播放引擎", r"internal/media/|\bmedia\b|\bvideo\b|\bhevc\b"),
        ("弹幕", r"danmaku|\bdanmaku\b"),
        ("网易云", r"netease"),
        ("番茄", r"internal/fq/|internal/sign/fq/|internal/app/fq_|\bfq\b|\bfanqie\b"),
        ("更新/安装", r"\bupdate\b|installer|internal/app/update"),
    ]
    for name, pattern in rules:
        if re.search(pattern, joined, re.I):
            tags.append(name)
    return tags or ["界面"]


def classify_commit(commit: dict, files: list[str]):
    """返回 (section, line_text) 或 None（与 Jvideo 无关）。"""
    message = commit["commit"]["message"]
    subject = message.splitlines()[0].strip()
    if len(commit.get("parents", [])) > 1:
        return None
    if subject.startswith(("release:", "Release", "版本 ")) or re.match(r"^v?\d+\.\d+\.\d+", subject):
        return None
    ctype, scopes, _ = parse_subject(subject)
    if ctype in SKIP_TYPES:
        return None
    if scopes and not (scopes - EXCLUDED_SCOPES):
        return None
    if OFFTOPIC_COMMIT.search(subject) and not OURS_COMMIT.search(subject):
        return None
    relevant_files = [
        f for f in files
        if not f.startswith(IGNORED_PREFIXES) and f not in IGNORED_FILES and not f.endswith("_test.go")
    ]
    if not relevant_files:
        return None
    if any(f.startswith("internal/sign/") for f in relevant_files) or URGENT.search(subject):
        section = "P0"
    elif ctype == "fix" or (not ctype and re.search(r"修复|修正|不再|恢复", subject)):
        section = "P1"
    else:
        section = "P2"
    date = commit["commit"]["author"]["date"][5:10]
    tags = "/".join(modules_for(relevant_files, scopes))
    url = commit["html_url"]
    subject = subject.replace("<!--", "").replace("-->", "")
    return section, f"**{tags}** [`{short(commit['sha'])}`]({url}) {date} {subject}"


def read_local_replace(module: str) -> str:
    gomod = Path(__file__).resolve().parent.parent / "go.mod"
    m = re.search(rf"^replace {re.escape(module)} => \S+ (\S+)$", gomod.read_text(), re.M)
    return m.group(1).rsplit("-", 1)[-1] if m else ""


def upstream_replaces(gh: GitHub) -> dict[str, tuple[str, str]]:
    text = gh.get(f"/repos/{UPSTREAM}/contents/go.mod", raw=True)
    out = {}
    for name, (module, _) in DEPS.items():
        m = re.search(rf"^replace {re.escape(module)} => (\S+) (\S+)$", text, re.M)
        if m:
            out[name] = (m.group(1), m.group(2))
    return out


def fetch_hg_config():
    try:
        req = urllib.request.Request(HG_CONFIG_URL, headers={"User-Agent": "jvideo-upstream-radar"})
        with urllib.request.urlopen(req, timeout=15) as resp:
            signed = json.loads(resp.read(64 << 10))
        return json.loads(base64.b64decode(signed["payload"]))
    except Exception as e:  # 热配置拿不到不影响其他检查，也不制造噪音
        print(f"::notice::红果热配置读取失败（忽略）: {e}")
        return None


def parse_body(body: str):
    state, items = {}, []
    m = re.search(r"<!-- radar-state:(\{.*?\}) -->", body or "", re.S)
    if m:
        state = json.loads(m.group(1))
    for line in (body or "").splitlines():
        lm = LINE.match(line.strip())
        if lm:
            items.append({"done": lm.group(1) != " ", "text": lm.group(2), "id": lm.group(3), "sec": lm.group(4)})
    return state, items


def render_body(state: dict, items: list[dict], head: str, now: str, repo: str) -> str:
    def line(it):
        mark = "x" if it["done"] else " "
        return f"- [{mark}] {it['text']} <!-- id:{it['id']} sec:{it['sec']} -->"

    parts = [
        f"<!-- radar-state:{json.dumps(state, ensure_ascii=False, sort_keys=True)} -->",
        f"由 `.github/workflows/upstream-radar.yml` 每 30 分钟自动更新。同步完一项就把它勾掉，"
        f"已勾选的会自动移到底部「已处理」。处理方法见 [docs/MAINTAINING.md](https://github.com/{repo}/blob/main/docs/MAINTAINING.md)。",
        "",
        f"最近检查：{now} · 上游 HEAD [`{short(head)}`](https://github.com/{UPSTREAM}/commit/{head})",
    ]
    open_items = [it for it in items if not it["done"]]
    for key, title in [("DEP", "📦 依赖与热配置")] + SECTIONS:
        sec = [it for it in open_items if it["sec"] == key]
        if not sec and key == "DEP":
            continue
        parts += ["", f"## {title}（{len(sec)}）"]
        parts += [line(it) for it in sec] or ["_暂无_"]
    done = [it for it in items if it["done"]][:DONE_KEEP]
    if done:
        parts += ["", f"<details><summary>已处理（最近 {len(done)} 条）</summary>", ""]
        parts += [line(it) for it in done]
        parts += ["", "</details>"]
    return "\n".join(parts) + "\n"


def trim_to_fit(state, items, head, now, repo, limit=60000):
    body = render_body(state, items, head, now, repo)
    while len(body) > limit:
        # 先丢最旧的已处理项，再丢最旧的 P2
        for pred in (lambda it: it["done"], lambda it: it["sec"] == "P2"):
            idx = [i for i, it in enumerate(items) if pred(it)]
            if idx:
                items.pop(idx[-1])
                break
        else:
            break
        body = render_body(state, items, head, now, repo)
    return body


def main() -> int:
    dry_run = "--dry-run" in sys.argv
    token = os.environ.get("GITHUB_TOKEN") or subprocess.run(
        ["gh", "auth", "token"], capture_output=True, text=True, check=True).stdout.strip()
    repo = os.environ.get("GITHUB_REPOSITORY", "deepfry666/jvideo")
    gh = GitHub(token)
    now_dt = dt.datetime.now(dt.timezone.utc)
    now = now_dt.astimezone(dt.timezone(dt.timedelta(hours=8))).strftime("%Y-%m-%d %H:%M（北京时间）")

    issues = gh.get(f"/repos/{repo}/issues?labels={LABEL}&state=open&per_page=5") or []
    issue = issues[0] if issues else None
    state, items = parse_body(issue["body"] if issue else "")
    known = {it["id"] for it in items}
    # 同一标题的提交（上游常把一个修复拣选到多个分支）只记一次
    seen_subjects = {re.sub(r"^.*?\d{2}-\d{2} ", "", it["text"]) for it in items if it["id"].startswith("c:")}
    new_items: list[dict] = []

    def add(item_id: str, sec: str, text: str):
        if item_id.startswith("c:"):
            subject = re.sub(r"^.*?\d{2}-\d{2} ", "", text)
            if subject in seen_subjects:
                return
            seen_subjects.add(subject)
        if item_id not in known:
            known.add(item_id)
            new_items.append({"done": False, "text": text, "id": item_id, "sec": sec})

    # 1. 上游提交
    head = gh.get(f"/repos/{UPSTREAM}/commits?per_page=1")[0]["sha"]
    base = state.get("mydouyin_sha") or BASELINE_SHA
    commits = []
    if base != head:
        page = 1
        while True:
            cmp = gh.get(f"/repos/{UPSTREAM}/compare/{base}...{head}?per_page=100&page={page}", ok404=True)
            if cmp is None:  # 上游改写了历史，退回按时间取最近 3 天
                since = (now_dt - dt.timedelta(days=3)).isoformat()
                commits = gh.get(f"/repos/{UPSTREAM}/commits?since={since}&per_page=100")[::-1]
                break
            commits += cmp["commits"]
            if len(cmp["commits"]) < 100:
                break
            page += 1
    for c in commits:
        detail = gh.get(f"/repos/{UPSTREAM}/commits/{c['sha']}")
        files = [f["filename"] for f in detail.get("files", [])]
        res = classify_commit(detail, files)
        if res:
            add(f"c:{short(c['sha'])}", *res)
    state["mydouyin_sha"] = head

    # 2. 上游 Issue 预警
    since = state.get("issues_since") or (now_dt - dt.timedelta(days=2)).strftime("%Y-%m-%dT%H:%M:%SZ")
    for it in gh.get(f"/repos/{UPSTREAM}/issues?state=all&since={since}&per_page=100&sort=created&direction=desc") or []:
        if "pull_request" in it or it["created_at"] < since:
            continue
        title = it["title"]
        if BREAK_ISSUE.search(title) and not OFFTOPIC_ISSUE.search(title):
            t = title.replace("<!--", "").replace("-->", "")
            closed = "（上游已关闭）" if it["state"] == "closed" else ""
            add(f"i:{it['number']}", "WARN",
                f"[#{it['number']}]({it['html_url']}) {it['created_at'][5:10]} {t}{closed}")
    state["issues_since"] = now_dt.strftime("%Y-%m-%dT%H:%M:%SZ")

    # 3. 依赖：上游 go.mod 的 replace 是否领先于 Jvideo
    for name, (path, version) in upstream_replaces(gh).items():
        module, sec = DEPS[name]
        theirs = version.rsplit("-", 1)[-1]
        ours = read_local_replace(module)
        if theirs and theirs != ours:
            add(f"d:{name}:{theirs}", "DEP" if sec != "P0" else "P0",
                f"**依赖** 上游把 `{name}` 升到 `{theirs}`（{path}），Jvideo 还在 `{ours or '未知'}`："
                f"运行 `./scripts/sync-dep.sh {name}`")

    # 4. 红果播放热配置（Jvideo 目前直接读取上游这份签名配置）
    cfg = fetch_hg_config()
    if cfg is not None:
        rev = cfg.get("revision")
        if state.get("hg_config_rev") not in (None, rev):
            add(f"h:{rev}", "DEP",
                f"**红果热配置** 上游发布 revision {rev}（{cfg.get('updated_at', '')}），"
                f"路由 {','.join(cfg.get('routes', []))}、版本 {cfg.get('version_name', '')}；"
                "Jvideo 用户会在 6 小时内自动拿到，检查内置默认值是否需要跟进")
        state["hg_config_rev"] = rev

    items = new_items + items
    body = trim_to_fit(state, items, head, now, repo)
    counts = {k: sum(1 for it in new_items if it["sec"] == k) for k in ("P0", "DEP", "P1", "P2", "WARN")}
    summary = "，".join(f"{k}×{v}" for k, v in counts.items() if v) or "无新增"
    print(f"新增: {summary}；API 调用 {gh.calls} 次")

    if dry_run:
        print(body)
        return 0

    if issue is None:
        if gh.get(f"/repos/{repo}/labels/{LABEL}", ok404=True) is None:
            gh.request("POST", f"/repos/{repo}/labels",
                       {"name": LABEL, "color": "0e8a16", "description": "上游 MyDouyin 同步雷达"})
        owner = repo.split("/")[0]
        issue = gh.request("POST", f"/repos/{repo}/issues",
                           {"title": ISSUE_TITLE, "body": body, "labels": [LABEL], "assignees": [owner]})
        print(f"已创建 {issue['html_url']}")
    else:
        gh.request("PATCH", f"/repos/{repo}/issues/{issue['number']}", {"body": body})

    if new_items:
        lead = "🚨 **有新的 P0**，建议尽快同步。" if counts["P0"] else "上游有新的相关变化。"
        shown = [it for it in new_items if it["sec"] in ("P0", "DEP", "WARN", "P1")][:30]
        lines = [f"- {it['text']}" for it in shown]
        more = len(new_items) - len(shown)
        comment = "\n".join([f"{lead}新增：{summary}", ""] + lines + ([f"", f"…另有 {more} 条见正文。"] if more > 0 else []))
        gh.request("POST", f"/repos/{repo}/issues/{issue['number']}/comments", {"body": comment})

        hook = os.environ.get("T3_RADAR_WEBHOOK", "").strip()
        if hook and counts["P0"]:
            payload = {
                "event": "upstream-radar",
                "priority": "P0",
                "issue": issue["html_url"],
                "upstream_head": head,
                "items": [it["text"] for it in new_items if it["sec"] == "P0"],
            }
            try:
                req = urllib.request.Request(hook, data=json.dumps(payload).encode(), method="POST",
                                             headers={"Content-Type": "application/json"})
                urllib.request.urlopen(req, timeout=15).read()
                print("已通知 T3 webhook")
            except Exception as e:
                print(f"::warning::T3 webhook 调用失败: {e}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
