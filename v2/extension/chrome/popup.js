const $ = (id) => document.getElementById(id);
const send = (msg) => chrome.runtime.sendMessage(msg);

async function init() {
  const prefs = await chrome.storage.sync.get({ hoverButton: true, altClick: true });
  for (const k of ["hoverButton", "altClick"]) {
    $(k).checked = prefs[k];
    $(k).addEventListener("change", () => chrome.storage.sync.set({ [k]: $(k).checked }));
  }

  const status = await send({ type: "status" });
  if (!status.ok) {
    $("dot").className = "dot off";
    $("status").textContent = status.error;
    return;
  }
  const s = status.data;
  $("dot").className = s.enabled && s.library ? "dot on" : "dot off";
  $("status").textContent = !s.library ? "Picman 还没有打开资源库" : !s.enabled ? `已连接「${s.library}」，但 Picman 里的图片采集已关闭` : `已连接资源库「${s.library}」`;
  if (!s.library) return;

  const f = await send({ type: "folders" });
  if (!f.ok) return;
  const sel = $("folder");
  for (const folder of f.data.folders) {
    const o = document.createElement("option");
    o.value = folder.path;
    o.textContent = folder.path === "/" ? folder.name : folder.path.slice(1);
    sel.appendChild(o);
  }
  if (!f.data.defaultFolder) {
    // Nothing chosen yet: the first save asks; or choose here.
    const o = document.createElement("option");
    o.value = "";
    o.textContent = "请选择保存位置…";
    o.disabled = true;
    sel.prepend(o);
  }
  sel.value = f.data.defaultFolder;
  if (f.data.defaultFolder && sel.value !== f.data.defaultFolder) {
    const o = document.createElement("option");
    o.value = o.textContent = f.data.defaultFolder;
    sel.prepend(o);
    sel.value = f.data.defaultFolder;
  }
  $("folderBox").hidden = false;
  sel.addEventListener("change", async () => {
    const r = await send({ type: "setDefault", folder: sel.value });
    if (!r.ok) $("status").textContent = r.error;
  });
}

init();
