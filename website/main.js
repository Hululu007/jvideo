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
