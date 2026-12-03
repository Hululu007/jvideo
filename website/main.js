document.documentElement.classList.add("js");

const calm = matchMedia("(prefers-reduced-motion: reduce)");

// 平台切换：点击、方向键，或首屏的播放键
const tabs = [...document.querySelectorAll('[role="tab"]')];
const bar = document.querySelector(".tabs");
const stage = document.querySelector(".window");
const pill = document.createElement("span");
pill.className = "pill";
bar.prepend(pill);
bar.classList.add("slide");
stage.classList.add("first");
const current = () => tabs.findIndex((t) => t.getAttribute("aria-selected") === "true");
function movePill() {
  const t = tabs[current()];
  pill.style.setProperty("--l", `${t.offsetLeft}px`);
  pill.style.setProperty("--r", `${t.offsetLeft + t.offsetWidth}px`);
}
movePill();
new ResizeObserver(movePill).observe(bar);
document.fonts.ready.then(movePill);

function select(tab, focus) {
  const from = current(), to = tabs.indexOf(tab);
  if (from !== to) {
    stage.classList.remove("first", "fwd", "back");
    stage.classList.add(to > from ? "fwd" : "back");
    for (const t of tabs) {
      const on = t === tab;
      t.setAttribute("aria-selected", on);
      t.tabIndex = on ? 0 : -1;
      document.getElementById(t.getAttribute("aria-controls")).classList.toggle("on", on);
    }
    movePill();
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
document.querySelector(".next").addEventListener("click", () => select(tabs[(current() + 1) % tabs.length]));

// 墨迹写完就撤掉遮罩
const mark = document.querySelector(".mark");
document.querySelector(".pen").addEventListener("animationend", () => mark.classList.add("done"));

// 丝绸光：高光跟着指针走，停下就不再逐帧
if (matchMedia("(hover: hover) and (pointer: fine)").matches) {
  const hero = document.querySelector(".hero"), ink = document.querySelector(".ink"), glint = document.querySelector(".glint");
  let x = 404, y = 351, tx = x, ty = y, frame = 0;
  const step = () => {
    x += (tx - x) * .12;
    y += (ty - y) * .12;
    glint.setAttribute("transform", `translate(${x.toFixed(1)} ${y.toFixed(1)})`);
    frame = Math.abs(tx - x) + Math.abs(ty - y) > .5 ? requestAnimationFrame(step) : 0;
  };
  hero.addEventListener("pointermove", (e) => {
    const m = ink.getScreenCTM();
    if (!m || calm.matches) return;
    const at = new DOMPoint(e.clientX, e.clientY).matrixTransform(m.inverse());
    tx = at.x; ty = at.y;
    mark.classList.add("lit");
    frame ||= requestAnimationFrame(step);
  });
  hero.addEventListener("pointerleave", () => mark.classList.remove("lit"));
}

// 进入视野时只触发一次
function once(el, ratio, run) {
  const io = new IntersectionObserver((entries) => {
    if (!entries.some((e) => e.isIntersecting)) return;
    io.disconnect();
    run();
  }, { threshold: ratio });
  io.observe(el);
}

// 墨线
const lines = document.querySelector(".native dl");
if (!calm.matches && lines.getBoundingClientRect().top > innerHeight) {
  lines.classList.add("wait");
  once(lines, .25, () => lines.classList.remove("wait"));
}

// 首屏渲染后预载其余截图，切换时不闪黑
addEventListener("load", () => stage.querySelectorAll("img").forEach((img) => { img.loading = "eager"; }));

// 老板键演示：第一次滚到时自己按一遍，之后交给访客
const key = document.querySelector(".key");
const desk = document.querySelector(".desk");
let demo = [];
function press(away) {
  key.setAttribute("aria-pressed", away);
  desk.classList.toggle("away", away);
  key.querySelector(".hint").textContent = away ? "再按一下，窗口回来" : "按下试试";
}
key.addEventListener("click", () => {
  demo.forEach(clearTimeout);
  const away = key.getAttribute("aria-pressed") !== "true";
  press(away);
  document.querySelector('[role="status"]').textContent = away ? "窗口已收进托盘" : "窗口已恢复";
});
if (!calm.matches) once(desk, .7, () => {
  if (key.getAttribute("aria-pressed") === "true") return;
  demo = [setTimeout(press, 700, true), setTimeout(press, 2500, false)];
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
