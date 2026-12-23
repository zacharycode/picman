// Picman 采集 — content script.
// Hover button, Alt+click and right-click saving, plus the toast that lets the
// user move or undo what was just saved. Everything lives in one shadow root.
(() => {
  if (window.__picmanCollector) return;
  window.__picmanCollector = true;

  const MIN_SIDE = 120;
  const TOAST_MS = 5000;
  const settings = { hoverButton: true, altClick: true, dragDock: true };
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

  // mediaAt is what the hover button saves: an image, or a video (its
  // current frame). Video players stack controls and overlays above the
  // video, so look deeper than for images.
  function mediaAt(x, y) {
    const els = document.elementsFromPoint(x, y);
    for (let i = 0; i < Math.min(els.length, 24); i++) {
      const el = els[i];
      if (el === host) continue;
      if (el instanceof HTMLImageElement && (el.currentSrc || el.src) && i < 8) return el;
      if (el instanceof HTMLVideoElement && el.videoWidth) return el;
      if (el instanceof HTMLCanvasElement && i < 8) return null;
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
.btn{position:fixed;display:none;align-items:center;justify-content:center;width:26px;height:26px;padding:0;border:0;border-radius:50%;
  background:rgba(0,0,0,.28);color:rgba(255,255,255,.92);cursor:pointer;pointer-events:auto;opacity:.75;
  box-shadow:0 0 0 .5px rgba(255,255,255,.25);backdrop-filter:blur(6px);-webkit-backdrop-filter:blur(6px);transition:opacity .12s,background .12s}
.btn:hover{opacity:1;background:rgba(37,99,235,.85)}
.btn svg{width:13px;height:13px}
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
<button class="btn" title="保存到 Picman" aria-label="保存到 Picman"><svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M8 2.5v8M4.5 7 8 10.5 11.5 7M3 13.5h10"/></svg></button>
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
    const img = mediaAt(lastXY[0], lastXY[1]);
    if (!img || !bigEnough(img)) {
      if (!btn.matches(":hover")) hideButton();
      return;
    }
    hovered = img;
    const r = img.getBoundingClientRect();
    const top = Math.max(r.top, 0) + 6;
    const right = Math.min(r.right, innerWidth) - 6;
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
    if (img instanceof HTMLVideoElement) saveFrame(img);
    else if (img) saveImage(img);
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
  let ctxVideo = null;
  addEventListener(
    "contextmenu",
    (e) => {
      ctxImg = imageAt(e.clientX, e.clientY);
      const m = mediaAt(e.clientX, e.clientY);
      ctxVideo = m instanceof HTMLVideoElement ? m : null;
    },
    true,
  );

  chrome.runtime.onMessage.addListener((msg) => {
    if (msg.type === "frameSave") {
      const v = ctxVideo || [...document.querySelectorAll("video")].find((x) => x.videoWidth && !x.paused) || document.querySelector("video");
      if (v) saveFrame(v);
      return;
    }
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

    // ask shows a folder picker in the toast and runs fn with the folder.
    function ask(t, s2, thumbURL, fn) {
      show({ state: "error", thumb: thumbURL, error: "" });
      current = { state: "pick", thumb: thumbURL };
      box.classList.remove("err");
      title.textContent = t;
      sub.textContent = s2;
      actions.replaceChildren();
      action("✕", hide, "act x");
      openPicker(fn);
    }

    // note shows a message; ms 0 keeps it until closed or replaced.
    function note(t, s2, thumbURL, { error = false, ms = TOAST_MS, spin = false } = {}) {
      current = { state: "note", thumb: thumbURL };
      box.style.display = "flex";
      box.classList.toggle("err", error);
      if (thumbURL) thumb.src = thumbURL;
      thumb.style.display = thumbURL ? "" : "none";
      picker.style.display = "none";
      title.textContent = t;
      sub.textContent = s2;
      actions.replaceChildren();
      if (spin) {
        const sp = document.createElement("span");
        sp.className = "spin";
        actions.appendChild(sp);
        clearTimeout(timer);
        return;
      }
      action("✕", hide, "act x");
      if (ms) arm(ms);
    }

    return { show, hide, pickFirst, ask, note };
  })();

  // ---------- saving captured pixels ----------

  // saveData saves a PNG made on the page (a screenshot), asking for the
  // save folder the first time.
  async function saveData(dataURL, filename, folder = "") {
    toast.show({ state: "saving", thumb: dataURL });
    const r = await send({
      type: "save",
      candidates: [dataURL],
      data: dataURL.split(",")[1],
      pageUrl: location.href,
      pageTitle: document.title,
      filename,
      folder,
    });
    if (!r.ok && r.needFolder && !folder) {
      toast.ask("选择保存位置", "以后采集的图片都存到这里，可在插件弹窗中修改", dataURL, async (f) => {
        await send({ type: "setDefault", folder: f });
        saveData(dataURL, filename, f);
      });
      return;
    }
    if (!r.ok) toast.show({ state: "error", thumb: dataURL, error: r.error });
    else toast.show({ state: r.data.duplicate ? "duplicate" : "saved", thumb: dataURL, asset: r.data });
  }

  function shotName() {
    const t = (document.title || location.hostname).replace(/[\\/:*?"<>|\r\n]+/g, " ").trim().slice(0, 40);
    const d = new Date();
    const p = (n) => String(n).padStart(2, "0");
    return `截图 ${t} ${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}.${p(d.getMinutes())}.${p(d.getSeconds())}.png`;
  }

  // capture takes the visible tab, with this page's own UI out of the way.
  async function capture() {
    host.style.visibility = "hidden";
    await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
    try {
      const r = await send({ type: "capture" });
      if (!r.ok) throw new Error(r.error);
      return r.data;
    } finally {
      host.style.visibility = "";
    }
  }

  async function crop(dataURL, rect) {
    const img = new Image();
    img.src = dataURL;
    await img.decode();
    const k = img.naturalWidth / innerWidth; // device pixels per CSS pixel
    const c = document.createElement("canvas");
    c.width = Math.round(rect.width * k);
    c.height = Math.round(rect.height * k);
    c.getContext("2d").drawImage(img, rect.left * k, rect.top * k, c.width, c.height, 0, 0, c.width, c.height);
    return c.toDataURL("image/png");
  }

  // ---------- video frames ----------

  // frameRect is where the video's picture is drawn on screen: inside its
  // box, letterboxed or cropped by object-fit.
  function frameRect(v) {
    const r = v.getBoundingClientRect();
    const fit = getComputedStyle(v).objectFit;
    const vw = v.videoWidth;
    const vh = v.videoHeight;
    if (fit === "fill" || !vw || !vh) return { left: r.left, top: r.top, width: r.width, height: r.height };
    const k = fit === "cover" ? Math.max(r.width / vw, r.height / vh) : Math.min(r.width / vw, r.height / vh);
    const w = vw * k;
    const h = vh * k;
    return { left: r.left + (r.width - w) / 2, top: r.top + (r.height - h) / 2, width: w, height: h };
  }

  function frameName(v) {
    const t = (document.title || location.hostname).replace(/[\\/:*?"<>|\r\n]+/g, " ").trim().slice(0, 40);
    const sec = Math.floor(v.currentTime || 0);
    const p = (n) => String(n).padStart(2, "0");
    return `视频帧 ${t} ${p(Math.floor(sec / 60))}m${p(sec % 60)}s.png`;
  }

  // saveFrame saves the frame the video shows now, at the video's own size.
  // A video from another site can't be read pixel by pixel (X, most CDNs),
  // so then the frame is taken from a screenshot of the tab.
  async function saveFrame(v) {
    const name = frameName(v);
    let dataURL = "";
    try {
      const c = document.createElement("canvas");
      c.width = v.videoWidth;
      c.height = v.videoHeight;
      c.getContext("2d").drawImage(v, 0, 0, c.width, c.height);
      dataURL = c.toDataURL("image/png"); // throws when the video is cross-origin
    } catch {
      dataURL = "";
    }
    if (!dataURL) {
      try {
        let fr = frameRect(v);
        const fits = fr.width <= innerWidth && fr.height <= innerHeight;
        const cut = fr.left < 0 || fr.top < 0 || fr.left + fr.width > innerWidth || fr.top + fr.height > innerHeight;
        if (fits && cut) {
          // Bring the whole picture on screen first, without moving the video.
          v.scrollIntoView({ block: "center", inline: "center" });
          await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
          fr = frameRect(v);
        }
        const left = Math.max(fr.left, 0);
        const top = Math.max(fr.top, 0);
        const rect = { left, top, width: Math.min(fr.left + fr.width, innerWidth) - left, height: Math.min(fr.top + fr.height, innerHeight) - top };
        if (rect.width < 8 || rect.height < 8) throw new Error("视频不在可见区域内");
        dataURL = await crop(await capture(), rect);
      } catch (e) {
        toast.note("保存视频帧失败", String(e.message || e), "", { error: true });
        return;
      }
    }
    saveData(dataURL, name);
  }

  async function captureVisible() {
    try {
      saveData(await capture(), shotName());
    } catch (e) {
      toast.note("截图失败", String(e.message || e), "", { error: true });
    }
  }

  // ---------- area capture ----------

  function captureArea() {
    if (root.querySelector(".shade")) return;
    const shade = document.createElement("div");
    shade.className = "shade";
    shade.innerHTML = `<div class="sel"><span class="dim"></span></div><div class="tip">拖动框选要截取的区域 · <kbd>Esc</kbd> 取消</div>`;
    root.appendChild(shade);
    const sel = shade.querySelector(".sel");
    const dim = shade.querySelector(".dim");
    let start = null;
    let rect = null;
    const end = () => {
      shade.remove();
      removeEventListener("keydown", onKey, true);
    };
    const onKey = (e) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        end();
      }
    };
    addEventListener("keydown", onKey, true);
    shade.addEventListener("pointerdown", (e) => {
      if (e.button !== 0) return;
      e.preventDefault();
      shade.setPointerCapture(e.pointerId);
      start = [e.clientX, e.clientY];
      shade.classList.add("dragging");
    });
    shade.addEventListener("pointermove", (e) => {
      if (!start) return;
      const left = Math.min(start[0], e.clientX);
      const top = Math.min(start[1], e.clientY);
      rect = { left, top, width: Math.abs(e.clientX - start[0]), height: Math.abs(e.clientY - start[1]) };
      Object.assign(sel.style, { display: "block", left: left + "px", top: top + "px", width: rect.width + "px", height: rect.height + "px" });
      dim.textContent = `${Math.round(rect.width)} × ${Math.round(rect.height)}`;
    });
    shade.addEventListener("pointerup", async () => {
      const r = rect;
      end();
      if (!r || r.width < 8 || r.height < 8) return;
      try {
        saveData(await crop(await capture(), r), shotName());
      } catch (e) {
        toast.note("截图失败", String(e.message || e), "", { error: true });
      }
    });
  }

  // ---------- drop bar: drag an image to the top of the page ----------

  let dragImg = null;
  const bar = document.createElement("div");
  bar.className = "dock";
  root.appendChild(bar);

  async function openDock() {
    const [f, rec] = await Promise.all([send({ type: "folders" }), send({ type: "recent" })]);
    if (!dragImg) return;
    bar.replaceChildren();
    const head = document.createElement("div");
    head.className = "dock-head";
    head.textContent = "拖到这里存进 Picman";
    bar.appendChild(head);
    const targets = [];
    const def = f.ok ? f.data.defaultFolder : "";
    if (def) targets.push({ path: def, label: "默认 · " + (def === "/" ? "库根" : def.slice(1)) });
    for (const p of rec.ok ? rec.data : []) if (p !== def && targets.length < 6) targets.push({ path: p, label: p === "/" ? "库根" : p.slice(1) });
    targets.push({ path: "", label: "选择文件夹…" });
    for (const t of targets) {
      const d = document.createElement("div");
      d.className = "slot" + (t.path ? "" : " more");
      d.textContent = t.label;
      d.addEventListener("dragenter", (e) => {
        e.preventDefault();
        d.classList.add("over");
      });
      d.addEventListener("dragover", (e) => {
        e.preventDefault();
        e.dataTransfer.dropEffect = "copy";
      });
      d.addEventListener("dragleave", () => d.classList.remove("over"));
      d.addEventListener("drop", (e) => {
        e.preventDefault();
        const img = dragImg;
        closeDock();
        if (!img) return;
        if (t.path) saveImage(img, { folder: t.path });
        else toast.pickFirst(img);
      });
      bar.appendChild(d);
    }
    bar.classList.add("on");
  }

  function closeDock() {
    dragImg = null;
    bar.classList.remove("on");
  }

  addEventListener(
    "dragstart",
    (e) => {
      if (!settings.dragDock) return;
      const t = e.target;
      const img = t instanceof HTMLImageElement ? t : t instanceof Element ? t.querySelector?.("img") : null;
      if (!img || !(img.currentSrc || img.src) || img.getBoundingClientRect().width < 40) return;
      dragImg = img;
      hideButton();
      openDock();
    },
    true,
  );
  addEventListener("dragend", closeDock, true);
  addEventListener("drop", () => setTimeout(closeDock, 0), true);

  // ---------- collect all images on the page ----------

  function formatOf(url) {
    const m = /^data:image\/([\w+.-]+)/i.exec(url);
    let f = m ? m[1] : (/\.(jpe?g|png|webp|gif|svg|avif|bmp|heic)(?:$|[?#])/i.exec(url) || [])[1] || "";
    if (!f) {
      try {
        f = new URL(url).searchParams.get("format") || new URL(url).searchParams.get("fm") || "";
      } catch {}
    }
    f = f.toLowerCase().replace("jpeg", "jpg").replace("svg+xml", "svg");
    return ["jpg", "png", "webp", "gif", "svg", "avif"].includes(f) ? f : "其他";
  }

  function pageImages() {
    const seen = new Map();
    const add = (url, el, w, h, img) => {
      if (!url || url.startsWith("blob:")) return;
      let abs;
      try {
        abs = new URL(url, location.href).href;
      } catch {
        return;
      }
      const prev = seen.get(abs);
      if (prev) {
        prev.w = Math.max(prev.w, w);
        prev.h = Math.max(prev.h, h);
        return;
      }
      seen.set(abs, { url: abs, el, img, w, h, format: formatOf(abs) });
    };
    for (const img of document.images) {
      const cands = candidatesFor(img);
      if (!cands.length) continue;
      add(cands[0], img, img.naturalWidth, img.naturalHeight, img);
      const it = seen.get(cands[0]);
      if (it) it.candidates = cands;
    }
    const og = document.querySelector('meta[property="og:image"], meta[name="twitter:image"]')?.content;
    if (og) add(og, null, 0, 0, null);
    let n = 0;
    for (const el of document.querySelectorAll("body *")) {
      if (++n > 4000) break;
      const bg = getComputedStyle(el).backgroundImage;
      if (!bg || bg === "none") continue;
      const r = el.getBoundingClientRect();
      if (r.width < 60 || r.height < 60) continue;
      for (const m of bg.matchAll(/url\(["']?([^"')]+)["']?\)/g)) add(m[1], el, 0, 0, null);
    }
    return [...seen.values()];
  }

  async function collectPage() {
    if (root.querySelector(".panel-wrap")) return;
    const items = pageImages();
    const wrap = document.createElement("div");
    wrap.className = "panel-wrap";
    wrap.innerHTML = `<div class="panel">
      <div class="p-head"><b>本页图片</b><span class="p-count"></span><span class="grow"></span>
        <span class="seg sizes"></span><span class="seg fmts"></span>
        <button class="act x close" title="关闭（Esc）">✕</button></div>
      <div class="grid"></div>
      <div class="p-foot"><button class="act all">全选</button><button class="act none">全不选</button>
        <span class="grow p-hint">点图片选择，按住 Shift 连选</span>
        <label class="p-folder">存到 <select></select></label>
        <button class="primary save" disabled>保存</button></div></div>`;
    root.appendChild(wrap);
    const q = (x) => wrap.querySelector(x);
    const grid = q(".grid");
    const picked = new Set();
    let minSide = 200;
    let fmt = "全部";
    let last = -1;
    let shown = [];

    // Sizes of images not yet known (backgrounds, lazy images) load as needed.
    for (const it of items) {
      if (it.w && it.h) continue;
      const im = new Image();
      im.onload = () => {
        it.w = im.naturalWidth;
        it.h = im.naturalHeight;
        render();
      };
      im.src = it.url;
    }

    const seg = (box, opts, get, set) => {
      box.replaceChildren();
      for (const [v, label] of opts) {
        const b = document.createElement("button");
        b.className = "chip" + (get() === v ? " on" : "");
        b.textContent = label;
        b.addEventListener("click", () => {
          set(v);
          seg(box, opts, get, set);
          render();
        });
        box.appendChild(b);
      }
    };
    seg(q(".sizes"), [[0, "全部尺寸"], [200, "≥200"], [500, "≥500"], [1000, "≥1000"]], () => minSide, (v) => (minSide = v));
    const fmts = ["全部", ...new Set(items.map((i) => i.format))];
    seg(q(".fmts"), fmts.map((f) => [f, f === "全部" ? "全部格式" : f.toUpperCase()]), () => fmt, (v) => (fmt = v));

    function visible(it) {
      if (fmt !== "全部" && it.format !== fmt) return false;
      if (!minSide) return true;
      return Math.max(it.w, it.h) >= minSide;
    }

    let frameReq = 0;
    function render() {
      if (frameReq) return;
      frameReq = requestAnimationFrame(() => {
        frameReq = 0;
        shown = items.filter(visible);
        grid.replaceChildren();
        shown.forEach((it, i) => {
          const t = document.createElement("div");
          t.className = "tile" + (picked.has(it) ? " on" : "");
          const im = document.createElement("img");
          im.src = it.url;
          im.loading = "lazy";
          const meta = document.createElement("span");
          meta.className = "meta";
          meta.textContent = (it.w ? `${it.w}×${it.h}` : "…") + " · " + it.format.toUpperCase();
          const tick = document.createElement("span");
          tick.className = "tick";
          tick.textContent = "✓";
          t.append(im, meta, tick);
          t.addEventListener("click", (e) => {
            if (e.shiftKey && last >= 0) {
              const [a, b] = [Math.min(last, i), Math.max(last, i)];
              const on = !picked.has(it);
              for (let k = a; k <= b; k++) on ? picked.add(shown[k]) : picked.delete(shown[k]);
            } else if (picked.has(it)) picked.delete(it);
            else picked.add(it);
            last = i;
            render();
          });
          grid.appendChild(t);
        });
        if (!shown.length) {
          const e = document.createElement("div");
          e.className = "empty";
          e.textContent = items.length ? "没有符合筛选的图片，试试放宽尺寸" : "这个页面上没有找到图片";
          grid.appendChild(e);
        }
        const n = [...picked].filter(visible).length;
        q(".p-count").textContent = `${shown.length} 张` + (shown.length !== items.length ? ` / 共 ${items.length}` : "");
        const save = q(".save");
        save.disabled = n === 0;
        save.textContent = n ? `保存 ${n} 张` : "保存";
      });
    }

    // Save folder: the default, or one picked here.
    const sel = q(".p-folder select");
    const f = await send({ type: "folders" });
    if (f.ok) {
      const def = f.data.defaultFolder;
      if (!def) sel.append(new Option("请选择文件夹…", ""));
      for (const fo of f.data.folders) sel.append(new Option(fo.path === "/" ? fo.name : fo.path.slice(1), fo.path));
      sel.value = def || "";
    } else {
      q(".p-hint").textContent = f.error;
    }

    const close = () => {
      wrap.remove();
      removeEventListener("keydown", onKey, true);
    };
    const onKey = (e) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        close();
      } else if ((e.metaKey || e.ctrlKey) && e.key === "a") {
        e.preventDefault();
        e.stopPropagation();
        shown.forEach((it) => picked.add(it));
        render();
      }
    };
    addEventListener("keydown", onKey, true);
    q(".close").addEventListener("click", close);
    wrap.addEventListener("click", (e) => e.target === wrap && close());
    q(".all").addEventListener("click", () => (shown.forEach((it) => picked.add(it)), render()));
    q(".none").addEventListener("click", () => (picked.clear(), render()));
    q(".save").addEventListener("click", async () => {
      const folder = sel.value;
      if (!folder) {
        sel.focus();
        q(".p-hint").textContent = "先选择要存到哪个文件夹";
        return;
      }
      const list = [...picked].filter(visible);
      close();
      let done = 0;
      let saved = 0;
      let dup = 0;
      let failed = "";
      const thumbURL = list[0]?.url;
      toast.note(`正在保存 0 / ${list.length}`, "存到 " + (folder === "/" ? "库根" : folder.slice(1)), thumbURL, { spin: true });
      const work = list.slice();
      const worker = async () => {
        for (let it; (it = work.shift()); ) {
          const r = await send({
            type: "save",
            candidates: it.candidates || [it.url],
            pageUrl: location.href,
            pageTitle: document.title,
            filename: filenameFor(it.img, it.url),
            folder,
          });
          done++;
          if (r.ok) r.data.duplicate ? dup++ : saved++;
          else failed = r.error;
          toast.note(`正在保存 ${done} / ${list.length}`, "存到 " + (folder === "/" ? "库根" : folder.slice(1)), thumbURL, { spin: true });
        }
      };
      await Promise.all([worker(), worker(), worker()]);
      const where = folder === "/" ? "库根" : folder.slice(1);
      const parts = [`${saved} 张已存到 ${where}`];
      if (dup) parts.push(`${dup} 张之前存过`);
      if (done - saved - dup) parts.push(`${done - saved - dup} 张失败`);
      toast.note(saved ? "批量保存完成" : "没有保存新图片", parts.join("，") + (failed ? `（${failed}）` : ""), thumbURL, { error: !saved && !!failed, ms: 7000 });
    });
    render();
  }

  chrome.runtime.onMessage.addListener((msg, _s, reply) => {
    const fn = { captureArea, captureVisible, collectPage }[msg.type];
    if (!fn) return;
    fn();
    reply({ ok: true });
  });

  // ---------- styles for the parts above ----------

  const extra = document.createElement("style");
  extra.textContent = `
.shade{position:fixed;inset:0;pointer-events:auto;cursor:crosshair;background:rgba(0,0,0,.28)}
.shade.dragging{background:transparent}
.sel{position:fixed;display:none;outline:1.5px solid #fff;box-shadow:0 0 0 100vmax rgba(0,0,0,.35)}
.dim{position:absolute;left:0;top:-24px;background:#1f4fe0;color:#fff;font-size:11px;padding:2px 6px;border-radius:4px;white-space:nowrap}
.tip{position:fixed;top:16px;left:50%;transform:translateX(-50%);background:rgba(24,24,27,.9);color:#fff;padding:7px 14px;border-radius:18px;font-size:12.5px}
.tip kbd{font:11px ui-monospace,monospace;border:1px solid rgba(255,255,255,.3);border-radius:4px;padding:0 4px}
.dock{position:fixed;top:-80px;left:50%;transform:translateX(-50%);display:flex;align-items:center;gap:8px;padding:10px 12px;
  background:rgba(24,24,27,.92);color:#fff;border-radius:14px;box-shadow:0 12px 36px rgba(0,0,0,.35);pointer-events:auto;
  backdrop-filter:blur(14px);-webkit-backdrop-filter:blur(14px);transition:top .18s ease-out;max-width:calc(100vw - 40px)}
.dock.on{top:14px}
.dock-head{font-weight:600;font-size:12.5px;color:#a1a1aa;padding:0 6px 0 2px;white-space:nowrap}
.slot{min-width:92px;max-width:180px;height:56px;display:flex;align-items:center;justify-content:center;padding:0 12px;border-radius:10px;
  border:1.5px dashed rgba(255,255,255,.28);font-size:12.5px;font-weight:600;text-align:center;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.slot.more{color:#a1a1aa;font-weight:500}
.slot.over{border-style:solid;border-color:#4f8dff;background:rgba(79,141,255,.22);color:#fff}
.panel-wrap{position:fixed;inset:0;background:rgba(0,0,0,.45);pointer-events:auto;display:flex;align-items:center;justify-content:center}
.panel{width:min(1100px,calc(100vw - 48px));height:min(780px,calc(100vh - 48px));display:flex;flex-direction:column;
  background:#18181b;color:#f4f4f5;border-radius:16px;box-shadow:0 24px 64px rgba(0,0,0,.5);overflow:hidden}
.p-head,.p-foot{display:flex;align-items:center;gap:10px;padding:12px 16px;flex:none}
.p-head{border-bottom:1px solid rgba(255,255,255,.08)}
.p-head b{font-size:15px}
.p-count{color:#a1a1aa;font-size:12px}
.grow{flex:1}
.seg{display:flex;gap:2px;background:rgba(255,255,255,.06);padding:2px;border-radius:8px}
.chip{border:0;background:none;color:#d4d4d8;height:24px;padding:0 9px;border-radius:6px;font-size:12px;cursor:pointer}
.chip.on{background:#3f3f46;color:#fff}
.grid{flex:1;overflow:auto;padding:14px 16px;display:grid;grid-template-columns:repeat(auto-fill,minmax(150px,1fr));gap:10px;align-content:start}
.tile{position:relative;aspect-ratio:1;border-radius:10px;background:#27272a;overflow:hidden;cursor:pointer;outline:2px solid transparent;outline-offset:-2px}
.tile img{width:100%;height:100%;object-fit:contain}
.tile:hover{outline-color:rgba(255,255,255,.25)}
.tile.on{outline:3px solid #4f8dff}
.meta{position:absolute;left:6px;bottom:6px;background:rgba(0,0,0,.6);color:#e4e4e7;font-size:10.5px;padding:1px 6px;border-radius:4px}
.tick{position:absolute;right:7px;top:7px;width:20px;height:20px;border-radius:50%;border:1.5px solid rgba(255,255,255,.7);background:rgba(0,0,0,.25);
  color:transparent;font-size:12px;display:flex;align-items:center;justify-content:center}
.tile.on .tick{background:#2563eb;border-color:#2563eb;color:#fff}
.empty{grid-column:1/-1;text-align:center;color:#71717a;padding:60px 0}
.p-foot{border-top:1px solid rgba(255,255,255,.08)}
.p-hint{color:#71717a;font-size:12px}
.p-folder{display:flex;align-items:center;gap:6px;color:#a1a1aa;font-size:12px}
.p-folder select{height:28px;min-width:160px;max-width:260px;border-radius:6px;background:#27272a;color:#fff;border:1px solid rgba(255,255,255,.14);padding:0 6px}
.primary{border:0;height:30px;padding:0 16px;border-radius:8px;background:#2563eb;color:#fff;font-weight:600;cursor:pointer}
.primary:disabled{background:#3f3f46;color:#a1a1aa;cursor:default}
`;
  root.appendChild(extra);
})();
