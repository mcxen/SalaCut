# SalaCut

快速剪辑桌面应用，用 [NSGo](https://nsgo.dev/)（`github.com/nsgo-dev/nsgo` v0.7.0）原生组件开发：
macOS 走 AppKit、Windows 走 Direct2D/DirectWrite、Linux 走 GTK 4、Web 走 DOM/WASM，同一份 Go 代码。

![SalaCut 剪辑页（Web 版渲染）](screenshots/salacut-0.2.0-web-剪辑页.png)

![SalaCut 裁剪页（Web 版渲染）](screenshots/salacut-0.2.0-web-裁剪页.png)

> 截图为 Web 版真实渲染（未打开视频，预览为占位）；macOS Liquid Glass 与
> Windows Mica 的实际观感以原生版为准。

## 平台原生效果

- **macOS 26+ Liquid Glass**：顶栏分段控件、时间轴卡片、右侧面板使用
  `core.Style{GlassEffect: core.GlassRegular, GlassInteractive: true, BackdropFilters: []core.Filter{core.Blur(18)}}`。
  在 macOS/iOS 26 上 `GlassEffect` 绘制真正的 Liquid Glass；其他平台用 backdrop blur 兜底
  （Android 12 需要这个 blur，见 NSGo styles 文档）。
- **Windows 11 原生材质**：`nsgo.WindowMaterial(core.WindowMaterialMica)` 给主窗口加
  Mica 系统背景（Windows 11 22H2+）；macOS 上同一选项是系统 vibrancy material，
  Linux 合成器上是半透明材质，其他目标忽略。需要 Acrylic 时换成
  `core.WindowMaterialAcrylic`（注意：Windows 上窗口必须以某种 material 启动，
  之后才能用 `desktop.SetWindowMaterial` 切换）。
- 控件全部是 NSGo `ui` 原生组件：`ui.Tabs`（分段控件）、`ui.Button`/`ui.IconButton`、
  `ui.Select`、`ui.Slider`、`ui.Checkbox`、`ui.Switch`（`SystemAuto` 时 macOS/iOS 用系统开关）、
  `ui.Input`；布局与状态用 `core.View`/`core.Text` + signals。

## 已实现

- **打开视频**（0.2.0）：顶栏「打开视频」用系统文件选择器（`core.Scope.PickFiles`，
  过滤 video/* 与常见扩展名）选文件，顶栏显示真实文件名；后台用 ffprobe 探测
  时长/分辨率/是否有音轨并更新状态，片段重置为整段、裁剪重置为全画面。
  ffprobe 缺失或探测失败时状态行明说，改用播放器 OnLoad 的时长/尺寸兜底
  （音轨未知，按无音轨导出），不崩。
- **真实预览**（0.2.0）：打开文件后预览区挂 `core.Video{Source: path}`（平台播放器），
  `PausedFunc`/`RateFunc` 跟随播放状态与片段速度，`OnProgress` 同步播放头、
  到片段终点自动停；逐帧/跳片段/时间轴点击/片段列表点击都经 `Ref.Seek` 同步到播放器。
  未打开文件时保留渐变占位画面与模拟播放头。裁剪页选区框叠加在视频上，
  坐标按真实源尺寸映射与钳制；选区比例按源尺寸等比计算。
- **真实导出执行**（0.2.0）：底栏「导出视频」先弹系统保存对话框
  （`core.Scope.ChooseSaveDestination`，默认名「原名_salacut.mp4」、默认目录为源文件同目录），
  平台无保存对话框时自动导出到源文件同目录并在状态行明说。ffmpeg 异步运行不阻塞 UI，
  `-progress pipe:1` 解析进度显示百分比，可取消（取消/失败删除半成品）。
  滤镜链：每片段 trim/crop/transpose/hflip/setpts/fade；有音轨时加
  atrim/asetpts + atempo（超 2×/低于 0.5× 自动链式分解）+ afade，
  concat v=1:a=1 并 map 音频（aac 192k）；无音轨 concat v=1:a=0。
  裁剪宽高自动取偶数（libx264 yuv420p 要求）。ffmpeg 不在 PATH 时状态行给中文安装提示
  （Windows：winget install Gyan.FFmpeg 并加入 PATH 后重启）；导出失败带 ffmpeg 末尾错误摘要。
  Windows 上 ffmpeg/ffprobe 以隐藏窗口方式启动，不闪控制台。
- 顶栏：应用名、文件名、玻璃分段控件（剪辑 / 画面裁剪 / 自动转正 / 选项）、
  撤销/重做按钮（历史栈未接）。
- 播放控制：时间码（总时长为真实源时长）、上一帧/下一帧（1/30s）、跳片段起止、
  播放/暂停（播放头在片段外时从片段起点播）、精度 1 帧徽标。
- 时间轴：片段色块（点击选中并跳到起点）、红色播放头、选中蓝色边框、
  新增片段、在此分割、设为起点/终点、缩放滑杆、总输出时长、快捷键提示。
  比例按真实源时长计算。
- 右侧剪辑页：片段列表（缩略图占位、起止、输出时长、速度）、删除片段、
  起点/终点卡片（±1 帧微调、跳转）、速度选择、淡入/淡出显示、裁剪尺寸、
  旋转方向选择、播放片段、反选复选框。
- 右侧裁剪页：选区比例（自由/原画/16:9/4:3/1:1/9:16）、精确坐标 X/Y/宽/高
  输入、应用/重置（重置为全画面）、旋转方向、水平镜像开关、去水印入口（仅记录选区）。
- 底栏：状态行随打开/探测/导出进度/选中片段实时更新；「输出配置」显示将执行的
  ffmpeg 命令（真实输入/输出路径）。

## 未实现 / 骨架

- 缩略图抽帧（片段列表/起点终点卡片仍是渐变占位）、文件拖放打开、多文件队列（2/5）。
- 自动转正（水平线检测）、去水印 delogo、撤销/重做历史栈、
  时间轴拖动把手改起止、选区角点拖动缩放、键盘快捷键绑定（界面已标注）未接。
- 预览不应用裁剪/淡入淡出（界面已注明，输出时生效）；旋转/镜像预览未做
  （速度已通过 RateFunc 预览）。竖屏视频的旋转元数据（rotation side data）未处理，
  ffprobe 宽高为编码尺寸。
- 时间轴点击定位的宽度是按默认窗口估算的（代码里有 TODO），应改用 `OnLayout`
  测真实宽度。导出编码参数固定（libx264 + aac），无格式/码率选项页。

## 构建与运行

需要 Go 1.27.5+。

```sh
# 安装 nsgo 工具（或用 go tool nsgo，go.mod 已声明 tool）
go install github.com/nsgo-dev/nsgo/cmd/nsgo@latest

nsgo dev                 # 本机运行（热重载）
nsgo dev -target web     # 浏览器运行
nsgo test                # headless 测试（nsgotest）
nsgo build               # 按 nsgo.yaml 打包 macos_arm64 / windows_x64 / linux_x64 / web
```

平台说明：

- macOS：AppKit 原生视图；Liquid Glass 需 macOS 26+，低版本自动退化为 blur。
  打包签名需要 Xcode（在 Mac 上构建 Apple 目标）。
- Windows：Direct2D/DirectWrite；Mica 需 Windows 11 22H2+，旧系统为不透明背景。
  只需 Go 即可构建 Windows 与 Web 包（可在 Mac/Windows 上交叉构建）。
- Linux：GTK 4.14+、Pango、Cairo；视频需 GStreamer 插件。
- 本仓库在 Linux VM 上验证：见下方验证记录（以实际结果为准）。

## 文件结构

```
app.go          界面与交互（Root、顶栏/预览/时间轴/右侧面板/底栏、signals 状态）
editor_media.go 打开文件（PickFiles + ffprobe）、真实预览（core.Video）、导出流程
probe.go        ffprobe 探测时长/分辨率/音轨
model.go        Segment / CropRect 模型、时间格式化
export.go       ffmpeg 导出计划生成 + 异步执行（进度/取消）
proc_*.go       Windows 隐藏 ffmpeg 控制台窗口
app_test.go     nsgotest 界面测试 + 导出计划测试
export_test.go  音频滤镜链测试 + 真实 ffmpeg 导出验证（无 ffmpeg 时 skip）
nsgo.yaml    应用名/id/版本/构建目标
go.mod       module example.com/salacut，pin nsgo v0.7.0
```

## 验证记录（2026-12-19，Linux VM，Go 1.27.5，NSGo v0.7.0）

- `go vet ./...` 通过。
- `go test ./...` 通过（nsgotest headless：界面渲染、剪辑↔裁剪页切换；导出计划参数）。
- `go tool nsgo doctor`：macos/windows/linux/web 均可构建；本机运行 Linux 需 GTK 4.14+（未装），
  Web 测试需 Chrome/Chromium（未装）。
- `go tool nsgo build -target windows_x64,web,linux_x64 -installers=false` 成功：
  `dist/SalaCut-0.1.0-windows_x64/SalaCut.exe`（13.1 MB）、
  `dist/SalaCut-0.1.0-web/`（26.4 MB，含 zip）、
  `dist/SalaCut-0.1.0-linux_x64/SalaCut`（11.9 MB）。
- `nsgo build` 全目标时 macos_arm64 编译到打包阶段因本机无 `codesign` 失败
  （`exec: "codesign": executable file not found`）；macOS 包需在 Mac 上构建/签名。
- 未做真机截图：headless nsgotest 不支持截图，`nsgo test -target web` 需 Chrome；
  Linux 原生运行需 GTK 4.14+。界面正确性由 headless 测试的文本/交互断言覆盖。

## 验证记录（2026-12-20，Linux VM，Go 1.27.5，NSGo v0.7.0，ffmpeg 8.1.2）

- `go vet ./...` 通过；`go test ./...` 通过（nsgotest 界面、导出计划含音频链、
  真实导出、取消）。
- 真实导出验证（`TestRealExport`）：ffmpeg 生成 3s 320×240 含音轨测试视频，
  ffprobe 探测为 320×240 / 3.0s / 有音轨；两片段（0.5–2.5s @2× 带淡入淡出 +
  0–1s @1×）裁剪 160×120 导出，ffprobe 核对输出 160×120 / 2.03s / 有音轨，
  与预期 2.0s 一致，进度回调到 100%。
- `go tool nsgo build -target windows_x64 -installers=false` 成功，见 dist 与
  打包 zip（大小见交付报告）。
- macOS 包本机无 codesign 未构建，需在 Mac 上构建/签名。
- 未做真机 GUI 验证：本机无桌面环境，打开文件/预览/保存对话框的实际交互
  需在 Windows（或 macOS）上试用确认；逻辑层（探测/滤镜/执行/进度/取消）已由测试覆盖。
