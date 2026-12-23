// Picman 采集 — service worker.
// Fetches image bytes (with the user's cookies), hands them to the Picman app
// over its loopback API, and keeps the right-click menu in sync.

const API = "http://127.0.0.1:41597/v1";
const MAX_BYTES = 64 << 20;
const RECENT_MAX = 6;

class PicmanError extends Error {
  constructor(message, status = 0) {
    super(message);
    this.status = status;
  }
}

async function api(path, body) {
  let res;
  try {
    res = await fetch(API + path, {
      method: body ? "POST" : "GET",
      headers: { "X-Picman-Client": "chrome-extension", ...(body ? { "Content-Type": "application/json" } : {}) },
      body: body ? JSON.stringify(body) : undefined,
    });
  } catch {
    throw new PicmanError("没有连接到 Picman，请先打开 Picman");
  }
  let data = {};
  try {
    data = await res.json();
  } catch {}
  if (!res.ok) throw new PicmanError(data.error || `Picman 返回 ${res.status}`, res.status);
  return data;
}

function toBase64(buf) {
  const bytes = new Uint8Array(buf);
  let s = "";
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000));
  return btoa(s);
}

async function fetchImage(url) {
  if (!/^https?:/i.test(url)) return null;
  try {
    const res = await fetch(url, { credentials: "include", cache: "force-cache" });
    if (!res.ok) return null;
    const type = res.headers.get("content-type") || "";
    if (type && !type.startsWith("image/") && !type.startsWith("application/octet-stream")) return null;
    const buf = await res.arrayBuffer();
    if (!buf.byteLength || buf.byteLength > MAX_BYTES) return null;
    return buf;
  } catch {
    return null;
  }
}

// candidates: best guess first (original-size URL), plain src last.
async function save({ candidates, pageUrl, pageTitle, filename, folder, data }) {
  const plain = candidates[candidates.length - 1];
  const req = { pageUrl, pageTitle, filename, folder: folder || "" };
  if (data) {
    req.imageUrl = plain.startsWith("data:") ? "" : plain;
    req.data = data;
  } else if (plain.startsWith("data:")) {
    req.imageUrl = plain;
  } else {
    for (const url of candidates) {
      const buf = await fetchImage(url);
      if (buf) {
        req.imageUrl = url;
        req.data = toBase64(buf);
        break;
      }
    }
    // Let Picman download it with the page as referer.
    if (!req.data) req.imageUrl = plain;
  }
  const out = await api("/save", req);
  if (folder) await remember(out.folder);
  return out;
}

async function remember(folder) {
  if (!folder) return;
  const { recent = [] } = await chrome.storage.local.get("recent");
  const next = [folder, ...recent.filter((f) => f !== folder)].slice(0, RECENT_MAX);
  await chrome.storage.local.set({ recent: next });
}

async function buildMenus() {
  await chrome.contextMenus.removeAll();
  const { recent = [] } = await chrome.storage.local.get("recent");
  chrome.contextMenus.create({ id: "area", title: "截取区域到 Picman", contexts: ["page", "selection", "link"] });
  chrome.contextMenus.create({ id: "visible", title: "截取可见页面到 Picman", contexts: ["page", "selection", "link"] });
  chrome.contextMenus.create({ id: "collect", title: "采集本页所有图片…", contexts: ["page", "selection", "link", "image"] });
  chrome.contextMenus.create({ id: "frame", title: "保存当前视频帧到 Picman", contexts: ["video"] });
  chrome.contextMenus.create({ id: "sep0", type: "separator", contexts: ["image"] });
  chrome.contextMenus.create({ id: "save", title: "保存图片到 Picman", contexts: ["image"] });
  chrome.contextMenus.create({ id: "saveTo", title: "保存图片到…", contexts: ["image"] });
  for (const f of recent) {
    chrome.contextMenus.create({ id: "folder:" + f, parentId: "saveTo", title: f === "/" ? "库根" : f.slice(1), contexts: ["image"] });
  }
  if (recent.length) chrome.contextMenus.create({ id: "sep", parentId: "saveTo", type: "separator", contexts: ["image"] });
  chrome.contextMenus.create({ id: "pick", parentId: "saveTo", title: "选择文件夹…", contexts: ["image"] });
}

chrome.runtime.onInstalled.addListener(buildMenus);
chrome.runtime.onStartup.addListener(buildMenus);
chrome.storage.onChanged.addListener((changes, area) => {
  if (area === "local" && changes.recent) buildMenus();
});

// tell asks the page's content script to do something, injecting it first in
// a tab opened before the extension was installed or reloaded.
async function tell(tabId, msg) {
  try {
    return await chrome.tabs.sendMessage(tabId, msg, { frameId: 0 });
  } catch {
    await chrome.scripting.executeScript({ target: { tabId }, files: ["content.js"] });
    return await chrome.tabs.sendMessage(tabId, msg, { frameId: 0 });
  }
}

const pageActions = { area: "captureArea", visible: "captureVisible", collect: "collectPage", frame: "frameSave" };

chrome.contextMenus.onClicked.addListener((info, tab) => {
  if (tab?.id && pageActions[info.menuItemId]) {
    tell(tab.id, { type: pageActions[info.menuItemId] }).catch(() => {});
    return;
  }
  if (!tab?.id || !info.srcUrl) return;
  let mode = "save";
  let folder = "";
  if (info.menuItemId === "pick") mode = "pick";
  else if (String(info.menuItemId).startsWith("folder:")) folder = String(info.menuItemId).slice(7);
  chrome.tabs.sendMessage(tab.id, { type: "contextSave", srcUrl: info.srcUrl, mode, folder }, { frameId: info.frameId ?? 0 }).catch(async () => {
    // No content script here (e.g. a page opened before install): save directly.
    try {
      await save({ candidates: [info.srcUrl], pageUrl: tab.url, pageTitle: tab.title, folder });
    } catch {}
  });
});

chrome.commands.onCommand.addListener(async (command, tab) => {
  const type = { "capture-area": "captureArea", "collect-page": "collectPage" }[command];
  if (type && tab?.id) tell(tab.id, { type }).catch(() => {});
});

chrome.runtime.onMessage.addListener((msg, sender, reply) => {
  const run = {
    // The visible part of the sender's tab, as a PNG data URL.
    capture: () => chrome.tabs.captureVisibleTab(sender.tab?.windowId, { format: "png" }),
    // From the popup: run a page action in the active tab.
    page: async () => {
      const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
      if (!tab?.id || !/^https?:/.test(tab.url || "")) throw new Error("这个页面不能采集，请在普通网页上使用");
      return tell(tab.id, { type: msg.action });
    },
    save: () => save(msg),
    folders: () => api("/folders"),
    status: () => api("/status"),
    setDefault: () => api("/default", { folder: msg.folder }),
    move: async () => {
      const out = await api("/move", { id: msg.id, folder: msg.folder });
      await remember(out.folder);
      return out;
    },
    undo: () => api("/undo", { id: msg.id }),
    recent: async () => (await chrome.storage.local.get("recent")).recent || [],
  }[msg.type];
  if (!run) return false;
  run().then(
    (data) => reply({ ok: true, data }),
    (err) =>
      reply({
        ok: false,
        error: err instanceof PicmanError ? err.message : String(err?.message || err),
        // 428: no save folder chosen yet; the page asks for one.
        needFolder: err instanceof PicmanError && err.status === 428,
      }),
  );
  return true;
});
