const $ = (id) => document.getElementById(id);
const send = (msg) => chrome.runtime.sendMessage(msg);

async function init() {
  const prefs = await chrome.storage.sync.get({ hoverButton: true, altClick: true, dragDock: true });
  for (const k of ["hoverButton", "altClick", "dragDock"]) {
    $(k).checked = prefs[k];
    $(k).addEventListener("change", () => chrome.storage.sync.set({ [k]: $(k).checked }));
  }
  $("keys").addEventListener("click", (e) => {
    e.preventDefault();
    chrome.tabs.create({ url: "chrome://extensions/shortcuts" });
  });

  // Page actions run in the active tab; the popup closes so it is not in the way.
  for (const [id, action] of [["collect", "collectPage"], ["area", "captureArea"], ["visible", "captureVisible"]]) {
    $(id).addEventListener("click", async () => {
      const r = await send({ type: "page", action });
      if (!r.ok) {
        $("msg").hidden = false;
        $("msg").textContent = r.error;
        return;
      }
      window.close();
    });
  }

  const status = await send({ type: "status" });
  if (!status.ok) {
    $("dot").className = "dot off";
    $("status").textContent = status.error;
    return;
  }
  const s = status.data;
  $("dot").className = s.enabled && s.library ? "dot on" : "dot off";
  $("status").textContent = !s.library ? "Picman 还没有打开资源库" : !s.enabled ? `「${s.library}」· 图片采集已关闭` : `已连接「${s.library}」`;
  if (!s.library || !s.enabled) return;
  for (const id of ["collect", "area", "visible"]) $(id).disabled = false;

  const f = await send({ type: "folders" });
  if (!f.ok) return;
  const sel = $("folder");
  if (!f.data.defaultFolder) {
    // Nothing chosen yet: the first save asks; or choose here.
    const o = new Option("请选择保存位置…", "");
    o.disabled = true;
    sel.append(o);
  }
  for (const folder of f.data.folders) {
    sel.append(new Option(folder.path === "/" ? folder.name : folder.path.slice(1), folder.path));
  }
  sel.value = f.data.defaultFolder || "";
  $("folderBox").hidden = false;
  sel.addEventListener("change", async () => {
    const r = await send({ type: "setDefault", folder: sel.value });
    if (!r.ok) $("status").textContent = r.error;
  });
}

init();
