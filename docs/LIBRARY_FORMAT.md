# Picman 资源库格式 v1

本文件定义 Mac、Web、iOS、Dropbox 和外部工具共同遵守的文件协议。资源库中的图片文件永远是第一数据源；所有客户端都必须能够在删除索引和缩略图后，仅依靠素材文件和开放元数据恢复。

## 同步内容

- 同步所有用户素材文件和普通子目录。
- 同步根目录 `.picman/settings.json`。
- 同步任意素材文件夹中的 `.picman.folder.json`。
- 不同步 `.picman/cache/**`；每台设备自行生成索引和缩略图。其中 `.picman/cache/text-index.jsonl` 是图片文字识别（OCR）索引：首行为 `{"version":1,"engine":"…"}`，其后每行一张图片 `{"path","bytes","mtimeNs","text"}`；文件大小或修改时间不符、或识别引擎变化时，客户端会重新识别，删除它只会触发重建。
- 同步 `.picman/sync/**`：各设备算好、供其他设备直接使用的结果（图片文字、尺寸、主色、占位图），见“共享索引”。
- `.picman/trash/**` 是当前资源库级回收站。启用 Dropbox 时它会跟随资源库同步，客户端不得把其中内容当作可见素材扫描。

## 资源库设置

`.picman/settings.json`：

```json
{
  "version": 1,
  "folderOrder": ["/Icons", "/Inspiration"]
}
```

客户端必须忽略并保留不认识的字段。对应 Schema：`schemas/library-settings.v1.schema.json`。

## 文件夹元数据

每个文件夹最多一个 `.picman.folder.json`，以当前文件名为键：

```json
{
  "version": 1,
  "assets": {
    "home.png": {
      "favorite": true,
      "note": "主导航图标",
      "tags": ["图标", "界面"],
      "sourceUrl": "https://example.com/home.png",
      "capturedAt": "2026-07-26T10:30:00"
    }
  }
}
```

`rating` 为可选的 1–5 星评分，缺省或 0 表示未评分（原生版新增，旧版按未知字段保留）。

重命名或移动素材时，客户端必须同时迁移对应条目。未知字段必须原样保留。对应 Schema：`schemas/folder-metadata.v1.schema.json`。

v1 不为每张图片创建一个 JSON 碎文件。一个文件夹只维护一份元数据文件，图片仍然是目录中的普通文件；这样兼顾可读性、同步效率和大量素材下的文件系统负担。

## 共享索引

`.picman/sync/<设备>/<分片>.jsonl` 让手机等设备不必重新计算就能按图片文字和颜色搜索。它跟随 Dropbox 同步，但仍是派生数据：删除后，由写它的设备在下次保存索引时重新生成。

- 每台设备只写自己的目录，因此不会产生 Dropbox 冲突副本；读取时合并所有设备的目录。设备名是本机随机标识（`mac-` 加 12 位十六进制），保存在本机应用设置目录，不放进资源库。
- 固定 64 个分片，文件名为 `00.jsonl` 到 `3f.jsonl`。分片号为相对路径（NFC、UTF-8）的 32 位 FNV-1a 哈希对 64 取余。内容没有变化的分片不得重写，避免无谓上传。
- 首行：`{"schema":"picman.shared-index","version":1,"device":"…","engine":"…"}`，`engine` 是文字识别引擎。`schema` 或 `version` 不认识时忽略整个文件。
- 其后每行一张图片：

```json
{"path":"Ads/poster.jpg","bytes":12929,"mtime":1666498000,"w":900,"h":380,"thumbHash":"…","palette":[{"hex":"2786B4","share":0.22}],"text":"年终特惠","read":true}
```

`mtime` 为整秒（Dropbox 不保留更高精度）。`bytes` 与 `mtime` 必须和当前文件一致，否则该行已过期，应忽略。`read` 为真表示已经识别过文字，即使没有识别到内容。除 `path`、`bytes`、`mtime` 外均可缺省。

## 写入规则

1. 读取现有 JSON 并保留未知字段。
2. 写入同目录临时文件。
3. 完整写入并关闭后，以原子重命名替换正式文件。
4. 解析失败时不得覆盖原文件，应向用户显示错误。
5. 通过 Dropbox 接口写入时必须带上读取到的 `rev`；版本已变化则重新读取，把本次改动的字段应用到最新内容后再写。
6. 同步冲突文件不得静默删除；未来客户端应提供冲突合并界面。

## 兼容规则

- `version` 缺失时按 v1 读取。
- 新客户端可以增加可选字段，不得改变已有字段含义。
- 需要破坏性变更时增加主版本，并保留旧版只读或迁移能力。
- 索引、缩略图、OCR、颜色分析和哈希都不是协议真相源。
