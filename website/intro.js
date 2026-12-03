// 首屏绘制前决定要不要放开场：每个会话一次；减弱动态效果、带锚点进入、后台标签页都不放
(() => {
  const root = document.documentElement;
  root.classList.add("js");
  if (matchMedia("(prefers-reduced-motion: reduce)").matches) return;
  root.classList.add("motion");
  try {
    if (location.hash || document.hidden || sessionStorage.getItem("intro")) return;
    sessionStorage.setItem("intro", "1");
  } catch { return; }
  root.classList.add("opening");
})();
