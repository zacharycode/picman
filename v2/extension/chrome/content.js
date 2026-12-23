// Picman 采集 — content script.
// Hover button, Alt+click and right-click saving, plus the toast that lets the
// user move or undo what was just saved. Everything lives in one shadow root.
(() => {
  if (window.__picmanCollector) return;
  window.__picmanCollector = true;

  const MIN_SIDE = 120;
  const TOAST_MS = 5000;
  const settings = { hoverButton: true, altClick: true };
  chrome.storage.sync.get(settings).then((v) => Object.assign(settings, v));
  chrome.storage.onChanged.addListener((c, area) => {
    if (area !== "sync") return;
    for (const k of Object.keys(settings)) if (c[k]) settings[k] = c[k].newValue;
    if (!settings.hoverButton) hideButton();
  });

  const send = (msg) =>
    chrome.runtime.sendMessage(msg).then(
      (r) => r || { ok: false, error: "扩展没有响应" },
      () => ({ ok: false, error: "扩展已更新，请刷新页面" }),
    );

  // ---------- image discovery ----------

  function imageAt(x, y) {
    const els = document.elementsFromPoint(x, y);
    for (let i = 0; i < Math.min(els.length, 8); i++) {
      const el = els[i];
      if (el === host) continue;
      if (el instanceof HTMLImageElement && (el.currentSrc || el.src)) return el;
      if (el instanceof HTMLVideoElement || el instanceof HTMLCanvasElement) return null;
    }
    return null;
  }

  function bigEnough(img) {
    const r = img.getBoundingClientRect();
    return r.width >= MIN_SIDE && r.height >= MIN_SIDE;
  }

  function srcsetBest(set) {
    let best = null;
    let bestScore = 0;
    for (const part of (set || "").split(/,\s+/)) {
      const [url, d = "1x"] = part.trim().split(/\s+/);
      if (!url) continue;
      const n = parseFloat(d) * (d.endsWith("w") ? 1 : 1000);
      if (n > bestScore) {
        bestScore = n;
        best = url;
      }
    }
    return best;
  }

  // Original-size variants for sites that serve shrunk images by URL.
  function upgrade(url) {
    let u;
    try {
      u = new URL(url, location.href);
    } catch {
      return [];
    }
    const out = [];
    if (u.hostname === "pbs.twimg.com" && u.pathname.startsWith("/media/")) {
      u.searchParams.set("name", "orig");
      out.push(u.href);
    } else if (/(^|\.)pinimg\.com$/.test(u.hostname) && /^\/\d+x\d*\//.test(u.pathname)) {
      out.push(u.href.replace(/\/\d+x\d*\//, "/originals/"));
    } else if (/(^|\.)sinaimg\.cn$/.test(u.hostname) && /^\/[a-z]+\d+\//.test(u.pathname)) {
      out.push(u.href.replace(/^(https?:\/\/[^/]+)\/[a-z]+\d+\//, "$1/large/"));
    }
    return out;
  }

  function candidatesFor(img, fallback) {
    const plain = img?.currentSrc || img?.src || fallback;
    const set = img ? srcsetBest(img.srcset) || srcsetBest(img.closest("picture")?.querySelector("source")?.srcset) : null;
    const list = [];
    for (const u of [...upgrade(set || plain), set, plain]) {
      if (!u) continue;
      const abs = new URL(u, location.href).href;
      if (!list.includes(abs)) list.push(abs);
    }
    return list;
  }

  function filenameFor(img, url) {
    let name = "";
    try {
      const u = new URL(url);
      name = decodeURIComponent(u.pathname.split("/").pop() || "");
      const fmt = u.searchParams.get("format");
      if (fmt && !/\.\w{2,5}$/.test(name)) name += "." + fmt;
    } catch {}
    const alt = (img?.alt || "").trim();
    if ((!name || /^[\w-]{20,}(\.\w+)?$/.test(name)) && alt && alt.length <= 60) {
      const ext = (name.match(/\.\w{2,5}$/) || [""])[0];
      name = alt.replace(/[\\/:*?"<>|\r\n]+/g, " ").trim() + ext;
    }
    return name;
  }

  async function blobToDataURL(url) {
    const blob = await (await fetch(url)).blob();
    return await new Promise((resolve, reject) => {
      const r = new FileReader();
      r.onload = () => resolve(r.result);
      r.onerror = reject;
      r.readAsDataURL(blob);
    });
  }

  async function saveImage(img, { srcUrl, folder } = {}) {
    let candidates = candidatesFor(img, srcUrl);
    if (!candidates.length) return;
    const thumb = candidates[candidates.length - 1];
    toast.show({ state: "saving", thumb });
    let data;
    try {
      if (thumb.startsWith("blob:")) {
        const dataURL = await blobToDataURL(thumb);
        candidates = [dataURL];
        data = dataURL.split(",")[1];
      }
    } catch {
      toast.show({ state: "error", thumb, error: "读取不到这张图片" });
      return;
    }
    const r = await send({
      type: "save",
      candidates,
      data,
      pageUrl: location.href,
      pageTitle: document.title,
      filename: filenameFor(img, candidates[0]),
      folder: folder || "",
    });
    if (!r.ok && r.needFolder && !folder) {
      // First save: choose where the extension saves from now on.
      toast.pickFirst(img, srcUrl, true);
      return;
    }
    if (!r.ok) toast.show({ state: "error", thumb, error: r.error });
    else toast.show({ state: r.data.duplicate ? "duplicate" : "saved", thumb, asset: r.data });
  }

  // ---------- shadow UI ----------

  const host = document.createElement("picman-collector");
  host.style.cssText = "all:initial;position:fixed;inset:0;pointer-events:none;z-index:2147483647;";
  const root = host.attachShadow({ mode: "closed" });
  root.innerHTML = `
<style>
:host{all:initial}
*{box-sizing:border-box;font:13px/1.35 -apple-system,BlinkMacSystemFont,"PingFang SC","Helvetica Neue",sans-serif;}
.btn{position:fixed;display:none;align-items:center;gap:5px;height:28px;padding:0 10px 0 8px;border:0;border-radius:14px;
  background:rgba(24,24,27,.86);color:#fff;font-weight:600;cursor:pointer;pointer-events:auto;
  box-shadow:0 2px 10px rgba(0,0,0,.25);backdrop-filter:blur(8px);-webkit-backdrop-filter:blur(8px)}
.btn:hover{background:#2563eb}
.btn svg{width:14px;height:14px}
.toast{position:fixed;right:18px;bottom:18px;width:316px;display:none;flex-direction:column;pointer-events:auto;
  background:rgba(28,28,31,.94);color:#f4f4f5;border-radius:12px;box-shadow:0 10px 32px rgba(0,0,0,.35);
  backdrop-filter:blur(14px);-webkit-backdrop-filter:blur(14px);overflow:hidden;animation:in .16s ease-out}
@keyframes in{from{transform:translateY(8px);opacity:0}}
.row{display:flex;align-items:center;gap:10px;padding:10px}
.thumb{width:40px;height:40px;border-radius:6px;object-fit:cover;background:#3f3f46;flex:none}
.text{flex:1;min-width:0}
.title{font-weight:600;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.sub{color:#a1a1aa;font-size:12px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.err .title{color:#fca5a5}
.act{border:0;background:rgba(255,255,255,.1);color:#f4f4f5;height:26px;padding:0 9px;border-radius:6px;cursor:pointer;font-size:12px;flex:none}
.act:hover{background:rgba(255,255,255,.2)}
.x{background:none;color:#a1a1aa;padding:0 4px}
.picker{display:none;border-top:1px solid rgba(255,255,255,.08);padding:8px}
.picker input{width:100%;height:28px;border-radius:6px;border:1px solid rgba(255,255,255,.14);background:rgba(0,0,0,.25);color:#fff;padding:0 8px;outline:none}
.picker input:focus{border-color:#3b82f6}
.list{max-height:216px;overflow:auto;margin-top:6px}
.item{display:flex;justify-content:space-between;gap:8px;padding:6px 8px;border-radius:6px;cursor:pointer;white-space:nowrap}
.item span:first-child{overflow:hidden;text-overflow:ellipsis}
.item .n{color:#71717a;font-size:11px}
.item.on{background:#2563eb}
.item.on .n{color:#dbeafe}
.label{color:#71717a;font-size:11px;padding:4px 8px 2px}
.spin{width:14px;height:14px;border:2px solid #52525b;border-top-color:#fff;border-radius:50%;animation:sp .7s linear infinite;flex:none}
@keyframes sp{to{transform:rotate(360deg)}}
</style>
<button class="btn" title="保存到 Picman（Alt+点击图片也可以）"><svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M8 2.5v8M4.5 7 8 10.5 11.5 7M3 13.5h10"/></svg><span>存</span></button>
<div class="toast"><div class="row"><img class="thumb" alt=""><div class="text"><div class="title"></div><div class="sub"></div></div><span class="actions"></span></div>
<div class="picker"><input placeholder="搜索文件夹，回车新建" spellcheck="false"><div class="list"></div></div></div>`;
  (document.body || document.documentElement).appendChild(host);
  new MutationObserver(() => {
    if (!host.isConnected) (document.body || document.documentElement).appendChild(host);
  }).observe(document.documentElement, { childList: true });

  const $ = (s) => root.querySelector(s);
  const btn = $(".btn");
  const box = $(".toast");

  // ---------- hover button ----------

  let hovered = null;
  let frame = 0;
  let lastXY = [0, 0];

  function hideButton() {
    btn.style.display = "none";
    hovered = null;
  }

  function placeButton() {
    frame = 0;
    if (!settings.hoverButton) return;
    const img = imageAt(lastXY[0], lastXY[1]);
    if (!img || !bigEnough(img)) {
      if (!btn.matches(":hover")) hideButton();
      return;
    }
    hovered = img;
    const r = img.getBoundingClientRect();
    const top = Math.max(r.top, 0) + 8;
    const right = Math.min(r.right, innerWidth) - 8;
    btn.style.display = "flex";
    btn.style.top = top + "px";
    btn.style.left = right - btn.offsetWidth + "px";
  }

  addEventListener(
    "pointermove",
    (e) => {
      lastXY = [e.clientX, e.clientY];
      if (!frame) frame = requestAnimationFrame(placeButton);
    },
    { passive: true, capture: true },
  );
  addEventListener("scroll", () => !btn.matches(":hover") && hideButton(), { passive: true, capture: true });
  document.addEventListener("mouseleave", () => !btn.matches(":hover") && hideButton());

  btn.addEventListener("click", (e) => {
    e.preventDefault();
    e.stopPropagation();
    const img = hovered;
    hideButton();
    if (img) saveImage(img);
  });

  // Alt+click on an image saves it (and stops Chrome's Alt+click download).
  addEventListener(
    "click",
    (e) => {
      if (!settings.altClick || !e.altKey || e.button !== 0 || e.metaKey || e.ctrlKey) return;
      const img = imageAt(e.clientX, e.clientY);
      if (!img) return;
      e.preventDefault();
      e.stopImmediatePropagation();
      saveImage(img);
    },
    true,
  );

  // Remember what was right-clicked so the menu can use the best URL.
  let ctxImg = null;
  addEventListener("contextmenu", (e) => (ctxImg = imageAt(e.clientX, e.clientY)), true);

  chrome.runtime.onMessage.addListener((msg) => {
    if (msg.type !== "contextSave") return;
    const img = ctxImg && [ctxImg.currentSrc, ctxImg.src].includes(msg.srcUrl) ? ctxImg : null;
    if (msg.mode === "pick") toast.pickFirst(img, msg.srcUrl);
    else saveImage(img, { srcUrl: msg.srcUrl, folder: msg.folder });
  });

  // ---------- toast ----------

  const toast = (() => {
    let timer = 0;
    let current = null;
    let folders = null;
    let onPick = null;
    const title = $(".title");
    const sub = $(".sub");
    const thumb = $(".thumb");
    const actions = $(".actions");
    const picker = $(".picker");
    const input = $(".picker input");
    const list = $(".list");
    const name = (f) => (f === "/" ? "库根" : f.slice(1));

    function arm(ms = TOAST_MS) {
      clearTimeout(timer);
      if (box.matches(":hover") || picker.style.display === "block") return;
      timer = setTimeout(hide, ms);
    }
    function hide() {
      clearTimeout(timer);
      box.style.display = "none";
      picker.style.display = "none";
      current = null;
      onPick = null;
    }
    box.addEventListener("mouseenter", () => clearTimeout(timer));
    box.addEventListener("mouseleave", () => arm(2500));

    function action(label, fn, cls = "act") {
      const b = document.createElement("button");
      b.className = cls;
      b.textContent = label;
      b.addEventListener("click", (e) => {
        e.stopPropagation();
        fn();
      });
      actions.appendChild(b);
    }

    function show(s) {
      current = s;
      box.style.display = "flex";
      box.classList.toggle("err", s.state === "error");
      if (s.thumb) thumb.src = s.thumb;
      thumb.style.display = s.thumb ? "" : "none";
      actions.replaceChildren();
      picker.style.display = "none";
      onPick = null;
      const spin = document.createElement("span");
      switch (s.state) {
        case "saving":
          title.textContent = "正在保存…";
          sub.textContent = "Picman";
          spin.className = "spin";
          actions.appendChild(spin);
          clearTimeout(timer);
          return;
        case "saved":
          title.textContent = "已存到 " + name(s.asset.folder);
          sub.textContent = s.asset.name;
          action("改文件夹", () => openPicker((f) => move(f)));
          action("撤销", undo);
          break;
        case "moved":
          title.textContent = "已移到 " + name(s.asset.folder);
          sub.textContent = s.asset.name;
          action("改文件夹", () => openPicker((f) => move(f)));
          action("撤销", undo);
          break;
        case "duplicate":
          title.textContent = "已在 " + name(s.asset.folder) + " 中";
          sub.textContent = "相同的图片之前存过了";
          break;
        case "undone":
          title.textContent = "已撤销保存";
          sub.textContent = "文件已从资源库删除";
          arm(1600);
          return;
        case "error":
          title.textContent = "保存失败";
          sub.textContent = s.error;
          sub.title = s.error;
          break;
      }
      action("✕", hide, "act x");
      arm(s.state === "error" ? 6000 : TOAST_MS);
    }

    async function move(folder) {
      const prev = current;
      show({ state: "saving", thumb: prev.thumb });
      const r = await send({ type: "move", id: prev.asset.id, folder });
      if (r.ok) show({ state: "moved", thumb: prev.thumb, asset: r.data });
      else show({ state: "error", thumb: prev.thumb, error: r.error });
    }

    async function undo() {
      const prev = current;
      show({ state: "saving", thumb: prev.thumb });
      const r = await send({ type: "undo", id: prev.asset.id });
      if (r.ok) show({ state: "undone", thumb: prev.thumb });
      else show({ state: "error", thumb: prev.thumb, error: r.error });
    }

    async function openPicker(fn) {
      onPick = fn;
      clearTimeout(timer);
      picker.style.display = "block";
      input.value = "";
      list.replaceChildren();
      input.focus();
      const [f, rec] = await Promise.all([send({ type: "folders" }), send({ type: "recent" })]);
      if (!f.ok) {
        picker.style.display = "none";
        show({ state: "error", thumb: current?.thumb, error: f.error });
        return;
      }
      folders = { all: f.data.folders, recent: rec.ok ? rec.data : [] };
      render();
    }

    function render() {
      const q = input.value.trim().toLowerCase();
      list.replaceChildren();
      const here = current?.asset?.folder;
      const match = (p) => p !== here && (!q || p.toLowerCase().includes(q) || name(p).toLowerCase().includes(q));
      const add = (label, items) => {
        if (!items.length) return;
        const l = document.createElement("div");
        l.className = "label";
        l.textContent = label;
        list.appendChild(l);
        for (const it of items) {
          const row = document.createElement("div");
          row.className = "item";
          row.dataset.path = it.path;
          const a = document.createElement("span");
          a.textContent = it.path === "/" ? it.name : it.path.slice(1);
          const n = document.createElement("span");
          n.className = "n";
          n.textContent = it.count ?? "";
          row.append(a, n);
          row.addEventListener("click", () => choose(it.path));
          row.addEventListener("mouseenter", () => list.querySelectorAll(".item").forEach((x) => x.classList.toggle("on", x === row)));
          list.appendChild(row);
        }
      };
      const byPath = new Map(folders.all.map((f) => [f.path, f]));
      const recent = folders.recent.filter((p) => match(p)).map((p) => byPath.get(p) || { path: p, name: name(p) });
      const rest = folders.all.filter((f) => match(f.path) && !folders.recent.includes(f.path));
      add("最近", q ? [] : recent);
      add(q ? "匹配" : "全部文件夹", q ? [...recent, ...rest] : rest);
      const first = list.querySelector(".item");
      if (first) first.classList.add("on");
      else if (q) {
        const l = document.createElement("div");
        l.className = "label";
        l.textContent = "回车新建「" + q.replace(/^\/+/, "") + "」";
        list.appendChild(l);
      }
    }

    function choose(path) {
      const fn = onPick;
      picker.style.display = "none";
      if (fn) fn(path);
    }

    input.addEventListener("input", render);
    input.addEventListener("keydown", (e) => {
      e.stopPropagation();
      if (e.key === "Escape") {
        picker.style.display = "none";
        current?.state === "pick" ? hide() : arm(2500);
      } else if (e.key === "Enter") {
        const on = list.querySelector(".item.on");
        const typed = input.value.trim().replace(/^\/+|\/+$/g, "");
        if (on) choose(on.dataset.path);
        else if (typed) choose("/" + typed);
      } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        const items = [...list.querySelectorAll(".item")];
        const i = items.findIndex((x) => x.classList.contains("on"));
        const next = items[Math.max(0, Math.min(items.length - 1, i + (e.key === "ArrowDown" ? 1 : -1)))];
        items.forEach((x) => x.classList.toggle("on", x === next));
        next?.scrollIntoView({ block: "nearest" });
      }
    });
    for (const t of ["keyup", "keypress"]) input.addEventListener(t, (e) => e.stopPropagation());

    // "保存图片到… → 选择文件夹": pick first, then save there.
    function pickFirst(img, srcUrl, asDefault = false) {
      const thumb = candidatesFor(img, srcUrl).pop();
      show({ state: "error", thumb, error: "" });
      current = { state: "pick", thumb };
      box.classList.remove("err");
      title.textContent = asDefault ? "选择保存位置" : "保存到…";
      sub.textContent = asDefault ? "以后采集的图片都存到这里，可在插件弹窗或 Picman 设置中修改" : "选择文件夹";
      actions.replaceChildren();
      action("✕", hide, "act x");
      openPicker(async (folder) => {
        if (asDefault) await send({ type: "setDefault", folder });
        saveImage(img, { srcUrl, folder });
      });
    }

    return { show, hide, pickFirst };
  })();
})();
