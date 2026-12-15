# LinkDesk 远程

LinkDesk 是基于 Sunshine 和 Moonlight 的双角色 Windows 应用。同一台电脑可发起远控，也可作为被控端。LinkDesk 管理电脑连接、被控服务、首次配对、画质预设、连接检测和局域网唤醒。串流和输入由 Sunshine 与 Moonlight 处理。

## 当前源码

Windows 0.6.66 · Android 0.6.41 · 原生鸿蒙 0.1.59

本仓库提供源码和构建脚本。下文的 `dist` 路径指本地构建产物。可先阅读[双端连接指南](docs/LinkDesk-0.6.65.md)、[浏览器预览版说明](tools/browser/README.md)和[直连信令说明](self-host/SIGNALING.md)。

鸿蒙 0.1.65 是独立的[安装确认内测版](tools/hap-lab/README.md)。安装前仍需电脑上的华为 SDK 已连接并获得目标设备授权。仅凭远控连接尚不能在异地安装 HAP。

## 连接第一台电脑

1. 在 Windows x64 电脑运行 `dist/LinkDesk-Windows-0.6.66-ipv4-preview.msi`。安装包包含主控、被控和直连组件。安装后打开「LinkDesk 远程」，在侧栏「新手教程」查看连接步骤。
2. 在要被控的电脑上打开「远程协助」，确认服务正在运行，首次使用时点「本机管理」，创建 Sunshine 管理员账号。默认自签名证书会在本机页面显示证书提示。可从同一页复制本机 IPv4 地址、打开 PIN 审批页和启停服务。停止会中断当前连接，系统重启后的行为由 Sunshine 服务启动类型决定。
3. 局域网连接可添加对方地址，并完成 Sunshine PIN 配对。通过 LinkDesk IPv6 或配置的共享信令连接码建立的加密直连可自动完成首次配对，无需另外输入 PIN。两台电脑可以互换角色。也可在「远程协助」里输入伙伴的地址进行临时连接。
4. 点「进入桌面」并检查桌面画面、声音、打字和鼠标操作。「快速启动」会打开给该设备配置的 Sunshine 应用名称。窗口或全屏、编解码器和音频输出可在 Moonlight 中设置。桌面指针适合办公，相对鼠标模式适合需要捕获指针的游戏。退出串流按 `Ctrl+Alt+Shift+Q`。

macOS 和 Linux 可直接运行对应的 [Moonlight PC](https://moonlight-stream.org/#downloads)，手动添加电脑并选择 `Desktop`。

## Android、iPhone 和 iPad

1. Android 手机上安装本地构建的 APK。首页可直接输入连接码、打开新手教程和切换语言。原生鸿蒙设备需使用为该设备签名的 HAP。iPhone 和 iPad 可使用 [Moonlight iOS/iPadOS](https://apps.apple.com/app/moonlight-game-streaming/id1000551566)。如果系统提示访问本地网络，允许后再添加电脑。
2. 先在系统中连接蓝牙键盘、蓝牙鼠标，或连接设备支持的 USB 键鼠。可先在本机应用中验证外设可用。
3. 在 LinkDesk Android、鸿蒙版或 Moonlight 中添加被控电脑。首次局域网配对需要 Sunshine PIN。通过已建立的 LinkDesk 直连邀请码配对则自动完成 PIN 握手。在 LinkDesk 的设备详情点击橙色「进入桌面」横幅，或在 Moonlight 应用列表里打开 Desktop。
4. 在远端记事本验收字母、数字、修饰键和常用组合键，再验收鼠标左键、右键、滚轮、按住拖动和触控。游戏还需单独验收相对移动、锁定鼠标和同时按下多键。Android 8 起有原生鼠标捕获机制，iPadOS 14 改善了相对鼠标和多按键输入，具体效果取决于操作系统、Moonlight 版本、外设和被控应用。iPhone 和 iPad 的 Bluetooth 键鼠由官方客户端支持。见 [Moonlight 输入指南](https://github.com/moonlight-stream/moonlight-docs/wiki/Setup-Guide#keyboardmousegamepad-input-options)。

## 异地连接

Windows 被控端可在「UDP 直连」里生成 IPv6 单码邀请。它要求双方能直达被控电脑的公网 IPv6 与 TCP 48108。首次 LinkDesk 直连配对由加密邀请自动授权。部署自建 HTTPS 信令服务后，LD-D 邀请可交换 IPv4 和 IPv6 打洞参数，媒体仍通过 UDP 直连。 [直连与信令说明](self-host/SIGNALING.md) · [自建中继部署说明](self-host/relay/README.md)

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

Android 客户端基于 Moonlight Android v12.2，对应源码、递归子模块和许可证位于本项目的 `android` 目录。使用 JDK 21、Android SDK 37、Build Tools 37 和 NDK 29.0.14206865，并按 [中继构建说明](self-host/relay/README.md) 指定中继组件的目录。Windows 下 GNU Make 和 NDK 对非 ASCII 路径可能有兼容性问题，可将 Android 源码复制到仅 ASCII 的构建目录。 [Moonlight Android 源码](https://github.com/moonlight-stream/moonlight-android/tree/v12.2)
