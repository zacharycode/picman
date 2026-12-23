# Picman 原生版

`v2/` 是面向 Apple Silicon 的 macOS 试用版。使用 Go 1.27.3、MyGo v1.0.0-beta.11 和 Metal 绘制窗口，发行构建使用 `CGO_ENABLED=0`。原版 React 和 Tauri 工程保留在仓库根目录，供逐页对照和文件兼容测试使用。

## 启动与打包

在 macOS 上安装 Go 和 Xcode 命令行工具后，从仓库根目录执行以下命令。

```sh
cd v2
CGO_ENABLED=0 go run ./cmd/picman
CGO_ENABLED=0 go run ./cmd/picman -library="/path/to/images"
./scripts/build-macos-app.sh
```

图片编解码库从固定版本的源码构建：libjpeg-turbo 3.2.2（JPEG 解码）、libjxl 0.13.0（JPEG XL）、libwebp 1.6.0（WebP 编码）和 jpegli（JPEG 编码）。`./scripts/build-codecs.sh` 拉取源码（需要 git、cmake 和 ninja），在 `build/deps/` 下静态编译，再生成只导出 `picman_*` 接口的四个 dylib（源码在 `native/`）。程序通过 purego 直接调用它们，不使用 CGO，也不启动子进程。打包脚本会自动构建并放入 `Contents/Frameworks`，许可证放在 `Contents/Resources/licenses`。开发时 `go run` 和测试从 `build/codecs/` 加载，也可用 `PICMAN_CODEC_DIR` 指定目录。缺少这些库时 JPEG 回退到 ImageIO 解码，JPEG XL 和压缩功能不可用。

打包脚本在 `build/native.XXXXXXXX/` 下新建独立目录，输出 Picman.app 和 arm64 安装镜像。脚本执行本机临时签名、签名校验和镜像校验。该构建未经 Developer ID 签名和 Apple 公证。调试驱动仅在带 `-tags e2e` 的测试构建中启用，发行构建排除自动化插件。

## 浏览与编辑

- 首次启动且没有可恢复的资源库时，应用在本机设置目录的 `Examples/DesignAssets` 中生成六张示例图片。示例库是可写副本，后续启动会保留改动。
- 用 ⌘O 选择资源库，用 ⌘1、⌘2、⌘3 切换自适应、瀑布流和列表。拖动分隔线改变侧栏尺寸，用 ⌘I 隐藏或显示详情。双击、空格或回车打开大图。用左右键切换，按 0 重置缩放。
- 视图按文件夹分别记住：在一个文件夹里换视图不影响其他文件夹，没换过的文件夹沿用原来的视图。
- 可按目录、标签、关键字、文件类型和缩略图状态筛选。右键点筛选按钮可按主色或收藏筛选。详情栏支持标签、收藏、备注和文字识别。
- 用 ⌘ 或 Shift 多选。拖入图片或按 ⌘V 采集，确认目标后才写入文件。旋转和批处理会改写原图，建议先用示例库试用。默认 ⌘⌫ 移入资源库回收站，清空后无法从应用恢复。
- 浏览器采集：插件放在固定文件夹（`~/Library/Application Support/app.picman.desktop/BrowserExtension/chrome`），Picman 每次启动都会把它更新到随应用附带的版本。第一次在「偏好设置 → 浏览器插件」复制路径，到 Chrome 或 Edge 的扩展页开启开发者模式，点「加载已解压的扩展程序」选这个文件夹；以后更新 Picman 后，只需在扩展页点插件上的刷新按钮。也可以下载 zip 拿到其他电脑使用。之后鼠标悬停在图片上点「存到 Picman」、⌥+点击图片、把图片拖到页面顶部的保存栏，或右键保存；还可以截取区域、截取可见页面、批量采集整页图片。图片存进默认文件夹（「浏览器插件」设置页或插件弹窗里可改），同时记录图片地址和来源页面，存完可以改文件夹或撤销。插件只通过本机 127.0.0.1:41597 与 Picman 通信，网页无法调用这个接口。
- 压缩图片：右键所选图片或侧栏文件夹，选「压缩」。JPG 和 PNG 会转为 JPEG XL（PNG 有时用无损 WebP，取更小者），分三档：无损（像素不变，JPG 可原样还原）、高画质（视觉无损，推荐）、更小。可限制最长边，也可移除 GPS 位置。每个结果都会重新解码校验，节省不足 5% 或小于 100 KB 的文件会跳过。标签、评分、备注、拍摄信息和色彩配置都会保留，原图移入资源库回收站，可整批撤销。确认后再删除原图，才会释放空间。
- JPEG XL 用内置 libjxl 解码，macOS 13 也能浏览。导出为 JPG 时，由 JPG 转码而来的 JPEG XL 会原样还原成原文件，其余用 jpegli 编码。「以 JPEG 格式分享」会把 JPEG XL 转成 JPEG。
- 偏好设置支持主题、快捷键、选择方向、采集开关、目录索引、缩略图重试与手动清理。标准缩略图最长边 240 像素，缓存不设容量上限。

## 视频、标注与互传

- 视频：收录 MP4、MOV、M4V、3GP，用系统硬件解码，不另带解码器。缩略图取第 1 秒的画面，网格上显示时长。大图里直接播放，空格播放 / 暂停，可拖动进度、静音；导出视频始终是原文件。WebM、MKV、AVI 系统不能解码，暂不收录。
- 标注：大图里按 E 或点顶栏的笔，可画矩形、椭圆、箭头、画笔、文字，打马赛克和模糊（快捷键 R、O、A、D、T、M、U，⌘Z 撤销）。⌘S 或「保存为新图片」在原图旁存一张「原名 标注」，原图不改动。
- 来源：插件存下的图片把图片地址和网页地址写进文件自身的「来源」信息（macOS 下载文件用的同一项，Finder「显示简介」里可见，Spotlight 可搜），图片字节不变；文件在 Finder 里复制、移动、隔空投送都会带着。详情栏显示来源，点击打开网页。以前存下、只记在资源库里的来源，查看时会补写进文件。
- 复制和拖出都是原图：⌘C 把所选文件本身和原始字节放进剪贴板，粘贴到聊天软件或 Finder 得到原文件，粘贴到设计软件得到原图；HEIC、WebP、AVIF、JPEG XL 另附一份 PNG，给不认这些格式的应用。
- 手机互传：点顶栏的手机图标，手机相机扫码打开网页，选照片或视频即传入插件的默认文件夹（未设置时为 Inbox）。电脑上选中的图片也会出现在网页里，长按即可存到手机。手机和电脑需连同一个 Wi-Fi，关掉窗口后链接失效。发到附近的 iPhone 可用右键「隔空投送…」，直接打开隔空投送。

## 录屏

- 点顶栏的摄像机按钮或按 ⌘⇧R：每块屏幕上会出现遮罩，鼠标所在的屏幕会高亮并标出名称和分辨率，避免多屏时录错。单击录整块屏幕，拖动框选区域后按回车或点「开始录制」，Esc 取消。右键按钮可以直接选择要录的整块屏幕。
- 录制时菜单栏显示计时，可以暂停、继续、停止；顶栏的红色计时胶囊单击即停止。录屏的区域边框和菜单栏图标本身不会被录进去。
- 在偏好设置「录屏」中设置画质、分辨率、帧率、编码（HEVC 体积最小，H.264 兼容最好）、鼠标指针、系统声音和麦克风（需要 macOS 15）。每块屏幕都有每分钟和每小时的体积上限预估。默认保存到 `~/Movies/Picman 录屏`。
- 实现：`internal/screenrec` 是 MyGo 原生模块（Swift）。ScreenCaptureKit 直接输出 4:2:0 帧，VideoToolbox 硬件编码，画面不变时不写帧，帧数据不经过 Go。
- 防丢失：录制中的文件名带「（录制中）」，每 2 秒写一个 MP4 分片并刷盘，断电、死机或强制退出最多丢失最后几秒，下次启动自动恢复为「（已恢复）」文件，无法恢复的保留为「（未完成）」，不会删除。磁盘剩余不足 1 GB、电量低于 5%、电脑睡眠或退出 Picman 时会先保存再停止。编码器出错时自动续录到新分段，保存时合并。
- 开发：修改 `swift/` 后执行 `mygo native check ./internal/screenrec`，再运行 `go test ./internal/screenrec`。测试用合成画面验证写入、崩溃恢复和断电截断，不需要录屏权限。打包脚本会把 `libScreenrec.dylib` 放进 `Contents/Frameworks`。首次录屏需要在「系统设置 › 隐私与安全性 › 录屏与系统录音」中允许 Picman。

## 文件和隐私

资源库遵循 [原版文件约定](../docs/LIBRARY_FORMAT.md)。根目录下的 `.picman/settings.json` 保存库配置，文件夹内的 `.picman.folder.json` 保存标签、收藏、备注及采集来源。`.picman/cache/` 保存可重建的索引和缩略图。`.picman/trash/` 包含已删除的原图和恢复信息。请勿把回收站当作缓存清理。

两个版本共用 `~/Library/Application Support/app.picman.desktop/settings.json`。兼容测试采用两个版本轮流打开同一资源库的方式，未验证两个版本同时写入。

文字识别默认在本机使用 Apple Vision。只有启用 OCR.space 并发起识别时，才会将待识别图像以 JPEG 形式发送到该服务。API 密钥以明文写入当前用户的设置文件，文件权限为 `0600`。

未配置原生更新源时，手动检查更新会查询 GitHub Releases，并提供发布页入口。构建时同时提供 `PICMAN_UPDATE_FEED` 和 `PICMAN_UPDATE_KEY` 才会启用 MyGo 签名更新。不要将 Tauri 更新包用作 MyGo 更新包。

## 回归测试

在 `v2/` 下执行。常规运行在缺少压力库时会跳过对应测试。竞态检测需要启用 CGO，发行版不依赖它。

```sh
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go test -p 1 -count=1 ./...
QA="$(mktemp -d "${TMPDIR:-/tmp}/picman-test.XXXXXXXX")"
node ../scripts/create-stress-library.mjs --output="$QA/stress" --count=25000 --folders=120
export PICMAN_STRESS_LIBRARY="$QA/stress"
PICMAN_UI_SHOTS="$QA/screens" CGO_ENABLED=0 go test -p 1 -count=1 -v ./...
CGO_ENABLED=1 go test -race -p 1 -count=1 ./...
./scripts/check-v1.sh
```

`PICMAN_UI_SHOTS` 保存 MyGo 测试渲染器生成的页面截图。真实 Metal 窗口可用 `go build -tags e2e -o "$QA/PicmanQA" ./cmd/picman` 配合 MyGo 自动化工具检查。请使用独立的 HOME 和测试资源库。

`check-v1.sh` 需要 Rust、Cargo 和 Python 3。它在临时目录构建原版后端，依次执行原版写入、Go 读写和原版复读，覆盖索引、缩略图、回收站以及附加信息。测试结束会清理临时后端与测试库。
