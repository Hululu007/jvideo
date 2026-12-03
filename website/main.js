const root = document.documentElement;
const $ = (s, el = document) => el.querySelector(s);
const $$ = (s, el = document) => [...el.querySelectorAll(s)];
const motion = root.classList.contains("motion");
const clamp = (v, a = 0, b = 1) => Math.min(b, Math.max(a, v));
const span = (p, a, b) => clamp((p - a) / (b - a));       // p 在 [a,b] 里走了多少
const ease = (t) => 1 - (1 - t) ** 3;
const inOut = (t) => (t < .5 ? 4 * t ** 3 : 1 - (-2 * t + 2) ** 3 / 2);

/* ---------- 标题按行拆开，逐行升起 ---------- */
for (const h of $$("[data-lines]")) {
  const lines = h.innerHTML.split(/<br\s*\/?>/);
  h.innerHTML = lines.map((l) => `<span class="ln"><span>${l}</span></span>`).join("");
  $$(".ln > span", h).forEach((s, i) => s.style.setProperty("--i", i));
}

/* ---------- 进入视野触发 ---------- */
function once(el, ratio, run, margin = "0px") {
  const io = new IntersectionObserver((es) => {
    if (!es.some((e) => e.isIntersecting)) return;
    io.disconnect();
    run();
  }, { threshold: ratio, rootMargin: margin });
  io.observe(el);
}
if (motion) {
  for (const list of $$(".details ul, .qa, .native dl")) [...list.children].forEach((el, i) => el.style.setProperty("--i", i % 3));
  const reveal = (el) => once(el, .05, () => el.classList.add("in"), "0px 0px -12% 0px");
  $$("[data-r], .native dl").forEach(reveal);
  $$("[data-lines]").forEach((h) => { if (!h.closest(".hero")) reveal(h); });
}

/* ---------- 平台切换 ---------- */
const tabs = $$('[role="tab"]');
const bar = $(".tabs");
const chaps = $(".chaps");
const story = $(".story");
const pill = document.createElement("span");
pill.className = "pill";
bar.prepend(pill);
let step = 0;
function movePill() {
  const t = tabs[step];
  pill.style.setProperty("--l", `${t.offsetLeft}px`);
  pill.style.setProperty("--r", `${t.offsetLeft + t.offsetWidth}px`);
}
function show(i) {
  if (i === step) return;
  chaps.classList.remove("fwd", "back");
  chaps.classList.add(i > step ? "fwd" : "back");
  step = i;
  tabs.forEach((t, n) => {
    t.setAttribute("aria-selected", n === i);
    t.tabIndex = n === i ? 0 : -1;
    document.getElementById(t.getAttribute("aria-controls")).classList.toggle("on", n === i);
  });
  movePill();
}
function go(i, focus) {
  const top = story.getBoundingClientRect().top + scrollY;
  scrollTo({ top: top + (story.offsetHeight - innerHeight) * ((i + .5) / tabs.length), behavior: "smooth" });
  if (focus) tabs[i].focus({ preventScroll: true });
}
tabs.forEach((tab, i) => {
  tab.addEventListener("click", () => go(i));
  tab.addEventListener("keydown", (e) => {
    const n = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: tabs.length - 1 }[e.key];
    if (n === undefined) return;
    e.preventDefault();
    go((n + tabs.length) % tabs.length, true);
  });
});
movePill();
new ResizeObserver(movePill).observe(bar);
document.fonts.ready.then(movePill);
// 提前取好后面几张，切换时不闪黑
once(story, 0, () => $$(".shot", story).forEach((img) => { img.loading = "eager"; }), "100% 0px");

/* ---------- 滚动驱动 ---------- */
const nav = $(".nav"), read = $(".read");
const links = $$(".nav .opt").map((a) => [a, $(a.hash)]);
const darks = $$("[data-dark]");
const hero = $(".hero"), ink = $(".ink"), pitch = $(".pitch"), layer = $(".layer"), cue = $(".cue");
const merge = $(".merge"), lines = $$(".lines p"), flies = $$(".fly"), one = $(".one");
const themes = $(".themes"), day = $(".day");
const pipe = $(".pipe"), pipeItems = $$(".pipe li");
const floats = $$("[data-speed]");
const final = $(".final"), endPen = $("#write-end .pen"), endPlay = $(".end-mark .play"), endMark = $(".end-mark");
// 四个图标的起点（屏宽、屏高比例）、转角、远近
const spots = [[-.33, -.25, -14, 1.1], [.34, -.28, 10, .86], [-.35, .27, 9, .92], [.33, .26, -11, 1.16]];
let box = {}, w = 0, h = 0, narrow = false;

function measure() {
  w = innerWidth; h = innerHeight; narrow = w <= 860;
  const at = (el) => { const r = el.getBoundingClientRect(); return { top: r.top + scrollY, height: r.height }; };
  box = { merge: at(merge), story: at(story), themes: at(themes), pipe: at(pipe), final: at(final), hero: at(hero),
    darks: darks.map(at), links: links.map(([, s]) => at(s)), page: document.documentElement.scrollHeight - h,
    floats: floats.map((el) => { const t = el.style.transform; el.style.transform = ""; const b = at(el); el.style.transform = t; return b; }) };
}
const through = (b, y) => clamp((y - b.top) / (b.height - h || 1));

function update() {
  const y = scrollY;
  // 导航：吸顶、深浅、当前位置、阅读进度
  nav.classList.toggle("stuck", y > 24);
  const line = y + 34;
  let dark = box.darks.some((b) => line >= b.top && line < b.top + b.height);
  const tp = motion ? through(box.themes, y) : 1;
  if (line >= box.themes.top && line < box.themes.top + box.themes.height) dark = motion ? tp < .5 : line < box.themes.top + box.themes.height / 2;
  nav.classList.toggle("dark", dark);
  let here = -1;
  box.links.forEach((b, i) => { if (y + h * .4 >= b.top) here = i; });
  links.forEach(([a], i) => a.classList.toggle("here", i === here));
  read.style.transform = `scaleX(${clamp(y / box.page)})`;
  if (!motion) return;

  // 首屏视差：墨迹、播放键、文字三层不同速；窄屏时标志在上方，只向上走，不压文字
  if (y < box.hero.height) {
    const k = narrow ? -.12 : .22;
    ink.style.transform = `translate3d(0, ${(y * k).toFixed(1)}px, 0) rotate(${(narrow ? 0 : y * .012).toFixed(2)}deg)`;
    layer.setAttribute("transform", `translate(0 ${(-y * (narrow ? .05 : .16)).toFixed(1)})`);
    pitch.style.transform = narrow ? "" : `translate3d(0, ${(y * .1).toFixed(1)}px, 0)`;
    hero.style.opacity = 1 - span(y, box.hero.height * .55, box.hero.height * .95);
    cue.style.opacity = 1 - span(y, 0, 160);
  }

  // 四合一：四句话各点亮一个图标，然后合成一个
  if (y > box.merge.top - h && y < box.merge.top + box.merge.height) {
    const p = through(box.merge, y), enter = span(y, box.merge.top - h, box.merge.top);
    const join = inOut(span(p, .6, .8));
    flies.forEach((el, i) => {
      const [sx, sy, turn, depth] = spots[i];
      const lit = span(p, i * .14, i * .14 + .05) * (1 - span(p, .56, .6)) * (1 - span(p, i * .14 + .12, i * .14 + .17));
      const x = sx * w * (narrow ? .9 : 1) * (1 - join), drift = (1 - enter) * h * .35 * depth - p * h * .06 * depth;
      const ty = (sy * h + drift) * (1 - join) - h * .06 * join;
      const s = depth * (1 + lit * .22) * (1 - join * .3);
      el.style.transform = `translate3d(${x.toFixed(1)}px, ${ty.toFixed(1)}px, 0) rotate(${(turn * (1 - join) + (i - 1.5) * 8 * join * (1 - join)).toFixed(1)}deg) scale(${s.toFixed(3)})`;
      el.style.opacity = (p < .56 ? .5 + .5 * Math.max(lit, span(p, .52, .56)) : 1) * (1 - span(p, .77, .81)) * ease(enter);
    });
    lines.forEach((el, i) => {
      const last = i === 4;
      const a = last ? span(p, .82, .9) : span(p, i * .14, i * .14 + .04) , b = last ? 0 : span(p, i * .14 + .11, i * .14 + .15);
      const first = i === 0 ? ease(span(enter, .6, 1)) : a;
      el.style.opacity = (last ? a : first) * (1 - b);
      el.style.transform = `translate3d(0, ${((1 - ease(last ? a : first)) * 48 - b * 48).toFixed(1)}px, 0)`;
    });
    const born = span(p, .77, .86), pop = ease(born);
    one.style.opacity = span(p, .77, .8);
    one.style.transform = `scale(${(.5 + pop * .5).toFixed(3)})`;
  }

  // 四个平台：窗口扶正，然后一屏一个
  if (y > box.story.top - h && y < box.story.top + box.story.height) {
    const up = ease(span(y, box.story.top - h * .9, box.story.top));
    chaps.style.setProperty("--tilt", `${((1 - up) * 22).toFixed(2)}deg`);
    chaps.style.setProperty("--zoom", (.82 + up * .18).toFixed(3));
    show(Math.min(tabs.length - 1, Math.floor(through(box.story, y) * tabs.length)));
  }

  // 深浅切换
  if (y > box.themes.top - h && y < box.themes.top + box.themes.height) day.style.setProperty("--x", `${(112 - inOut(span(tp, .12, .88)) * 124).toFixed(2)}%`);

  // 画面链路
  const pp = span(y + h, box.pipe.top + h * .25, box.pipe.top + box.pipe.height + h * .42);
  pipe.style.setProperty("--p", pp.toFixed(4));
  pipeItems.forEach((li, i) => li.classList.toggle("on", pp >= i / pipeItems.length - .001 && pp > 0));

  // 图片视差
  floats.forEach((el, i) => {
    const b = box.floats[i], mid = b.top + b.height / 2 - (y + h / 2);
    if (Math.abs(mid) < h * 1.4) el.style.transform = `translate3d(0, ${(-mid * el.dataset.speed).toFixed(1)}px, 0)`;
  });

  // 收尾：再写一遍，这次由滚动来写
  const fp = span(y + h, box.final.top + h * .2, box.final.top + h * 1.0);
  endPen.style.strokeDashoffset = 1 - inOut(clamp(fp / .85));
  const pr = ease(span(fp, .82, 1));
  endPlay.style.opacity = pr;
  endPlay.style.scale = 1.5 - pr * .5;
  endMark.style.transform = `translate3d(0, ${((1 - fp) * 90).toFixed(1)}px, 0)`;
}
let frame = 0;
const tick = () => { frame ||= requestAnimationFrame(() => { frame = 0; update(); }); };
addEventListener("scroll", tick, { passive: true });
new ResizeObserver(() => { measure(); tick(); }).observe(document.body);
addEventListener("resize", () => { measure(); tick(); });
measure();
update();

/* ---------- 丝绸光：高光跟着指针走，停下就不再逐帧 ---------- */
const mark = $(".mark");
if (motion && matchMedia("(hover: hover) and (pointer: fine)").matches) {
  const glint = $(".glint");
  let x = 404, y = 351, tx = x, ty = y, raf = 0;
  const flow = () => {
    x += (tx - x) * .12;
    y += (ty - y) * .12;
    glint.setAttribute("transform", `translate(${x.toFixed(1)} ${y.toFixed(1)})`);
    raf = Math.abs(tx - x) + Math.abs(ty - y) > .5 ? requestAnimationFrame(flow) : 0;
  };
  hero.addEventListener("pointermove", (e) => {
    const m = ink.getScreenCTM();
    if (!m) return;
    const at = new DOMPoint(e.clientX, e.clientY).matrixTransform(m.inverse());
    tx = at.x; ty = at.y;
    mark.classList.add("lit");
    raf ||= requestAnimationFrame(flow);
  });
  hero.addEventListener("pointerleave", () => mark.classList.remove("lit"));
}

/* ---------- 开场 ---------- */
const title = $("h1");
$("#write .pen").addEventListener("animationend", () => mark.classList.add("done"));
(() => {
  if (!root.classList.contains("opening")) { title.classList.add("in"); return; }
  const intro = $(".intro"), im = $(".intro-mark");
  mark.classList.add("done");
  scrollTo({ top: 0, behavior: "instant" });
  // 幕布上的白墨迹与首屏的黑墨迹重合，一起从屏幕中央移到首屏位置，幕布掀过处由白变黑
  const to = ink.getBoundingClientRect();
  Object.assign(im.style, { left: `${to.left}px`, top: `${to.top}px`, width: `${to.width}px`, height: `${to.height}px` });
  const s = Math.min(innerWidth * .56, innerHeight * .62) / to.width;
  const dx = (innerWidth - to.width * s) / 2 - to.left, dy = (innerHeight - to.height * s) / 2 - to.top;
  const from = `translate(${dx}px, ${dy}px) scale(${s})`;
  im.style.transform = from;
  mark.style.transformOrigin = "0 0";
  mark.style.transform = from;
  intro.classList.add("ready");
  let opened = false;
  const open = (fast) => {
    if (opened) return;
    opened = true;
    const t = { duration: fast === true ? 450 : 1150, easing: "cubic-bezier(.76, 0, .18, 1)", fill: "forwards" };
    for (const el of [im, mark]) el.animate([{ transform: from }, { transform: "none" }], t);
    intro.animate([{ clipPath: "inset(0 0 0 0)" }, { clipPath: "inset(0 0 100% 0)" }], t).finished.then(() => {
      mark.getAnimations().forEach((a) => a.cancel());
      mark.style.transform = mark.style.transformOrigin = "";
      root.classList.remove("opening");
      intro.remove();
      measure();
      update();
    });
    setTimeout(() => title.classList.add("in"), t.duration * .45);
    for (const e of ["wheel", "touchmove", "keydown"]) removeEventListener(e, skip);
  };
  const skip = () => open(true);
  for (const e of ["wheel", "touchmove", "keydown"]) addEventListener(e, skip, { passive: true });
  intro.addEventListener("click", skip);
  setTimeout(open, 1750);
})();

/* ---------- 老板键演示：第一次滚到时自己按一遍，之后交给访客 ---------- */
const key = $(".key"), desk = $(".desk");
let demo = [];
function press(away) {
  key.setAttribute("aria-pressed", away);
  desk.classList.toggle("away", away);
  $(".hint", key).textContent = away ? "再按一下，窗口回来" : "按下试试";
}
key.addEventListener("click", () => {
  demo.forEach(clearTimeout);
  const away = key.getAttribute("aria-pressed") !== "true";
  press(away);
  $('[role="status"]').textContent = away ? "窗口已收进托盘" : "窗口已恢复";
});
if (motion) once(desk, .7, () => {
  if (key.getAttribute("aria-pressed") === "true") return;
  demo = [setTimeout(press, 700, true), setTimeout(press, 2500, false)];
});

/* ---------- 复制校验值 ---------- */
const copy = $(".copy");
copy.addEventListener("click", async () => {
  const code = $("[data-sha]");
  try {
    await navigator.clipboard.writeText(code.textContent);
    copy.textContent = "已复制";
  } catch {
    getSelection().selectAllChildren(code);
    copy.textContent = "已选中";
  }
  setTimeout(() => { copy.textContent = "复制"; }, 2000);
});

/* ---------- 主站同源提供 latest.json，发新版后页面自动跟上；取不到就保留页面里的版本 ---------- */
(async () => {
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
    const fill = (sel, text) => $$(sel).forEach((el) => { el.textContent = text; });
    $$("[data-dl]").forEach((a) => { a.href = `https://download.imfourj.cn/jvideo/releases/v${version}/${name}`; });
    fill("[data-ver]", version);
    fill("[data-size]", `${Math.round(asset.size / 1e6)} MB`);
    fill("[data-sha]", sha);
    root.dataset.version = version;
  } catch { /* 保留现有版本 */ }
})();
