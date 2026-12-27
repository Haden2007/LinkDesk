# LinkDesk 远程

LinkDesk 是基于 Sunshine 和 Moonlight 的双角色 Windows 应用。同一台电脑可发起远控，也可作为被控端。LinkDesk 管理电脑连接、被控服务、首次配对、画质预设、连接检测和局域网唤醒。串流和输入由 Sunshine 与 Moonlight 处理。

## [下载 Windows x64 0.6.83 预览版](https://github.com/Haden2007/LinkDesk/releases/tag/v0.6.83)

[下载 Android 0.6.47 APK](https://github.com/Haden2007/LinkDesk/releases/download/android-v0.6.47/LinkDesk-Android-0.6.47-debug.apk) · [仅语音通话与备用连接](docs/Android-0.6.46.md) · [鸿蒙附件（需自行签名）](https://github.com/Haden2007/LinkDesk/releases/tag/v0.6.81)。安装前请核对发布页中的 SHA-256。

## 当前源码

Windows 0.6.83 · Android 0.6.47 · 原生鸿蒙 0.1.59 · 鸿蒙内测 0.1.100

Android 0.6.47 在远控画面中接通双向通话后，默认只播放通话人声，避免与电脑混音重复。可临时点「电脑声音」恢复混音，挂断后恢复通话前的设置。

日常连接两台电脑时，在被控端点「邀请连接」，将连接码粘贴到控制端的「连接其他电脑」。双方通过信令服务交换加密的连接参数，优先用 ICE 探测 IPv4 和 IPv6 的 UDP 路径，通过 QUIC 加密传输。两端均为 Windows 0.6.82 或更高版本时，普通固定码在直连建连失败后可自动尝试 iroh 备用连接。公共测试中继可能看到连接元数据，可在「设置 → 高级网络设置」关闭备用连接。[手动 iroh 实验](tools/iroh/README.md)仍使用单独的临时码。

两端升级到 Windows 0.6.83 后，接听方允许一次语音通话，发起方点击「仅语音」即可通话，不传输桌面。固定码仍可用于以后远控，请只分享给可信设备。详见[通话步骤、测试与限制](docs/LinkDesk-0.6.83.md)、[仅观看](docs/Windows-ViewOnly.md)和 [Windows AI 协作](docs/Windows-Agent.md)。

Windows 控制其他电脑时可在「设置」填写分辨率和码率，帧率下拉可选 30、60、90、120、144 FPS。默认请求动态码率，上限 30 Mbps，省流预设为 6 Mbps。被控时由发起连接的一端选择画质。

移动端远控过程中打开「操作 → 显示」，可一起调整分辨率、帧率、码率和动态码率。点「应用并重连」保存并短暂重连同一台电脑。直接返回会取消这组改动。屏幕刷新率和网络条件会限制实际帧率。

移动端新配置默认请求动态码率，上限 30 Mbps，已保存的数值保留，可在「显示」关闭。Windows 0.6.68 起支持的 Intel Quick Sync HEVC SDR 4:2:0 编码路径可按丢包情况调节码率，初始目标为 3 至 60 Mbps 时生效。其他路径沿用固定目标。首次升级到鸿蒙 0.1.81 会启用新默认值，之后记住手动选择。

本仓库提供源码和构建脚本。下文的 `dist` 路径指本地构建产物。可先阅读[双端连接指南](docs/LinkDesk-0.6.65.md)、[浏览器预览版说明](tools/browser/README.md)和[直连信令说明](self-host/SIGNALING.md)。

鸿蒙 0.1.77 是独立的[安装确认内测版](tools/hap-lab/README.md)，包含[视频传输和网络诊断](docs/LinkDesk-0.6.67.md)、[固定设备恢复和实验性动态码率](docs/LinkDesk-0.6.68.md)、[切网与小帧分包优化](docs/LinkDesk-0.6.69.md)、[直连回执丢失处理](docs/LinkDesk-0.6.70.md)和[成帧缺口与码率建议](docs/MatePad-0.1.77.md)。安装前仍需电脑上的华为 SDK 已连接并获得目标设备授权。仅凭远控连接尚不能在异地安装 HAP。

## 扫码或粘贴连接码

Android 0.6.43 起可从「设备 → ＋ → 扫码连接」或「远程协助 → 扫码连接」打开相机，也可以选择系统相册里的二维码截图。识别在设备本地完成，连接码和二维码截图都应妥善保管。

已配置[共享信令](self-host/SIGNALING.md)的 Windows 被控端，在「远程连接 → 邀请连接」生成通用连接码。已有 LD-F 固定邀请可以继续用，保留「后台接收」即可。连接码默认隐藏，可按需显示、复制或展示二维码。

鸿蒙内测版打开「我的设备 → ＋ → 扫码连接」，也可以粘贴同一串码。另一台 Windows 电脑在「远程连接」页的「连接其他电脑」一栏粘贴后按回车。首次配对成功后，直接选择已保存的电脑。每次建连时会尝试可用的 IPv4 和 IPv6 路径，切网后可能需要重连。Windows 新界面只接收单串连接码，旧的 LD4 和 LD6P 手动应答邀请需要在被控端重新生成通用连接码。

二维码包含完整的访问凭据。只向可信设备展示，避免分享截图。二维码窗口两分钟后自动关闭，固定邀请仍然有效。需要停止授权时，请在「邀请连接」中点「撤销邀请」。

## 连接第一台电脑

1. 在 Windows x64 电脑运行 `LinkDesk-Windows-0.6.83-x64.msi`。安装包包含主控、被控和直连组件。安装后从开始菜单打开「LinkDesk 远程」。
2. 在被控电脑的「远程连接」页面开启「允许被控」，点「邀请连接」。初次使用时生成连接码，以后可复用已保存的邀请。关闭「允许被控」会停止被控服务并中断当前串流。
3. 另一台电脑在「远程连接」粘贴连接码后点「连接」。电脑也可通过托盘菜单「输入连接码」选择仅传文件。邀请端展开「文件与剪贴板」选择要分享或接收的内容。
4. 设置页可选择画质、桌面鼠标模式和本机音频选项。退出串流按 `Ctrl+Alt+Shift+Q`。

macOS 和 Linux 可直接运行对应的 [Moonlight PC](https://moonlight-stream.org/#downloads)，手动添加电脑并选择 `Desktop`。

## Android、iPhone 和 iPad

1. Android 手机上安装本地构建的 APK。首页可直接输入连接码、打开新手教程和切换语言。原生鸿蒙设备需使用为该设备签名的 HAP。iPhone 和 iPad 可使用 [Moonlight iOS/iPadOS](https://apps.apple.com/app/moonlight-game-streaming/id1000551566)。如果系统提示访问本地网络，允许后再添加电脑。
2. 先在系统中连接蓝牙键盘、蓝牙鼠标，或连接设备支持的 USB 键鼠。可先在本机应用中验证外设可用。
3. 在 LinkDesk Android、鸿蒙版或 Moonlight 中添加被控电脑。首次局域网配对需要 Sunshine PIN。通过已建立的 LinkDesk 直连邀请码配对则自动完成 PIN 握手。在 LinkDesk 的设备详情点击橙色「进入桌面」横幅，或在 Moonlight 应用列表里打开 Desktop。
4. 在远端记事本验收字母、数字、修饰键和常用组合键，再验收鼠标左键、右键、滚轮、按住拖动和触控。游戏还需单独验收相对移动、锁定鼠标和同时按下多键。Android 8 起有原生鼠标捕获机制，iPadOS 14 改善了相对鼠标和多按键输入，具体效果取决于操作系统、Moonlight 版本、外设和被控应用。iPhone 和 iPad 的 Bluetooth 键鼠由官方客户端支持。见 [Moonlight 输入指南](https://github.com/moonlight-stream/moonlight-docs/wiki/Setup-Guide#keyboardmousegamepad-input-options)。

## 网络设置

Windows 0.6.78 已内置信令地址。新电脑点「邀请连接」即可自动登记，用二维码或连接码配对，无需提交设备 ID。连接码可用于访问电脑，请只分享给可信设备。服务只交换加密的连接参数，IPv4 / IPv6 直连仍取决于双方网络。

如需自建服务，可在「设置 → 高级网络设置」保存 HTTPS 地址。留空保存可恢复默认配置。已保存的邀请继续使用原地址。详见[直连与信令说明](self-host/SIGNALING.md)和[自建中继部署说明](self-host/relay/README.md)。

## 与 CrossDesk 的取舍

| 用途 | CrossDesk | LinkDesk |
| --- | --- | --- |
| 连接 | 设备 ID、P2P、TURN 回退，可自托管 | 局域网地址配 PIN，IPv6 单码直连，或部署共享信令交换 IPv4/IPv6 打洞候选地址。Windows「检测连接」会显示 TCP 47989 可达性和握手耗时。 |
| 客户端 | 桌面、网页、移动端和终端，另有 DeskHub 桌面墙 | Windows 双角色应用、Android APK、iOS/iPadOS 通过 Moonlight。 |
| 串流 | 提供远程桌面、视频、音频、键鼠 | 复用 Sunshine 与 Moonlight 的硬件编解码、画质设置、手柄、触控与外接键鼠能力。实际画质和延迟取决于网络、显卡和终端。 |
| 办公协作 | 会话内文件传输、文本剪贴板、多显示器切换和隐私屏，具体功能因客户端而异 | Windows 主控可输入剪贴板文本，多显示器切换依赖被控组件。 |

LinkDesk 的连接码支持自建中继。P2P 直连、网页主控、会话内双向文件和剪贴板传输仍待接入。 [CrossDesk 项目](https://github.com/kunkundi/crossdesk) · [CrossDesk 功能说明](https://www.crossdesk.cn/features/)

## 唤醒和扩展功能

- 局域网唤醒使用被控端网卡的 MAC 地址、UDP 9 和所填 IPv4 广播地址。电脑需在 BIOS/UEFI 和网卡设置中开启 Wake-on-LAN，通常要使用有线网卡，且与发送端处于同一广播域。关机、睡眠和休眠下的实际唤醒能力取决于电脑和网卡。
- 多屏可使用支持该操作的 Sunshine 版本切换被采集的显示器。显示器切换、应用目录、编码器等设置由 Sunshine 管理。 [Sunshine 使用文档](https://docs.lizardbyte.dev/projects/sunshine/latest/md_docs_2getting__started.html#shortcuts)
- 自定义触屏键位、串流内拖拽传文件、双向剪贴板同步、虚拟副屏与隐私屏、统一账号设备列表、麦克风回传和公网 P2P 直连属于后续功能。功能范围参考 [UU 远程功能指引](https://uuyc163.net/help/guidelines/index.html)。

## 构建

使用 .NET 10 SDK 和 WiX 5.0.2。在项目根目录执行以下命令生成双角色安装包。构建脚本校验官方组件的 SHA-256 并生成联网安装包。

```powershell
dotnet tool install --global wix --version 5.0.2
wix extension add --global WixToolset.BootstrapperApplications.wixext/5.0.2 WixToolset.Util.wixext/5.0.2
.\installer\Build.ps1
```

构建直连 MSI 时，`installer/Build-Direct.ps1` 还需要与所用 WiX 版本匹配的 `WixToolset.Firewall.wixext`。例如使用 WiX 6.0.2 时，先运行 `wix extension add --global WixToolset.Firewall.wixext/6.0.2`。

LinkDesk 将设备和 Moonlight 路径保存在 `%LOCALAPPDATA%\LinkDesk\devices.json`。Sunshine 的管理账号和 Moonlight 的配对信息由各自的程序管理。卸载 LinkDesk 会保留共享的 Sunshine 和 Moonlight。需要同时移除被控服务时，在 Windows「已安装的应用」中另行卸载 Sunshine。

在全新 Android 源码中，初始化子模块后需应用动态码率补丁。已有 `linkdeskAdaptiveRate` 字段的工作目录可跳过这一步。

```powershell
$patch = (Resolve-Path engines/android-adaptive-rate.patch).Path
git -C android/app/src/main/jni/moonlight-core/moonlight-common-c apply --check $patch
if ($LASTEXITCODE -eq 0) { git -C android/app/src/main/jni/moonlight-core/moonlight-common-c apply $patch }
```

Android 客户端基于 Moonlight Android v12.2，对应源码、递归子模块和许可证位于本项目的 `android` 目录。使用 JDK 21、Android SDK 37、Build Tools 37 和 NDK 29.0.14206865，并按 [中继构建说明](self-host/relay/README.md) 指定中继组件的目录。Windows 下 GNU Make 和 NDK 对非 ASCII 路径可能有兼容性问题，可将 Android 源码复制到仅 ASCII 的构建目录。 [Moonlight Android 源码](https://github.com/moonlight-stream/moonlight-android/tree/v12.2)
