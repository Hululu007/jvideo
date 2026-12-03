document.documentElement.classList.add("js");

// 平台切换：点击或方向键
const tabs = [...document.querySelectorAll('[role="tab"]')];
const stage = document.querySelector(".window");
stage.classList.add("first");
function select(tab, focus) {
  stage.classList.remove("first");
  for (const t of tabs) {
    const on = t === tab;
    t.setAttribute("aria-selected", on);
    t.tabIndex = on ? 0 : -1;
    document.getElementById(t.getAttribute("aria-controls")).classList.toggle("on", on);
  }
  if (focus) tab.focus();
}
tabs.forEach((tab, i) => {
  tab.addEventListener("click", () => select(tab));
  tab.addEventListener("keydown", (e) => {
    const n = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: tabs.length - 1 }[e.key];
    if (n === undefined) return;
    e.preventDefault();
    select(tabs[(n + tabs.length) % tabs.length], true);
  });
});
// 首屏渲染后预载其余截图，切换时不闪黑
addEventListener("load", () => stage.querySelectorAll("img").forEach((img) => { img.loading = "eager"; }));

// 老板键演示
const key = document.querySelector(".key");
key.addEventListener("click", () => {
  const away = key.getAttribute("aria-pressed") !== "true";
  key.setAttribute("aria-pressed", away);
  document.querySelector(".desk").classList.toggle("away", away);
  key.querySelector(".hint").textContent = away ? "再按一下，窗口回来" : "按下试试";
  document.querySelector('[role="status"]').textContent = away ? "窗口已收进托盘" : "窗口已恢复";
});

// 复制校验值
const copy = document.querySelector(".copy");
copy.addEventListener("click", async () => {
  const code = document.querySelector("[data-sha]");
  try {
    await navigator.clipboard.writeText(code.textContent);
    copy.textContent = "已复制";
  } catch {
    getSelection().selectAllChildren(code);
    copy.textContent = "已选中";
  }
  setTimeout(() => { copy.textContent = "复制"; }, 2000);
});

// 主站同源提供 latest.json，发新版后页面自动跟上；取不到就保留页面里的版本
(async () => {
  const root = document.documentElement;
  const get = async (url) => {
    const r = await fetch(url);
    if (!r.ok) throw new Error(url);
    return r;
  };
  try {
    const latest = await (await get("latest.json")).json();
    const version = latest.tag_name.replace(/^v/, "");
    if (!/^\d+\.\d+\.\d+$/.test(version) || version === root.dataset.version) return;
    const name = `jvideo-setup-${version}-amd64.exe`;
    const asset = latest.assets.find((a) => a.name === name);
    const sums = await (await get(`releases/v${version}/SHA256SUMS.txt`)).text();
    const sha = sums.split("\n").map((l) => l.trim().split(/\s+/)).find((l) => l[1] === name)[0];
    if (!/^[0-9a-f]{64}$/.test(sha)) return;
    const fill = (sel, text) => document.querySelectorAll(sel).forEach((el) => { el.textContent = text; });
    document.querySelectorAll("[data-dl]").forEach((a) => { a.href = `https://download.imfourj.cn/jvideo/releases/v${version}/${name}`; });
    fill("[data-ver]", version);
    fill("[data-size]", `${Math.round(asset.size / 1e6)} MB`);
    fill("[data-sha]", sha);
    root.dataset.version = version;
  } catch { /* 保留现有版本 */ }
})();
