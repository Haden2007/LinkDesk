## Android 0.6.46 测试版

下载 **LinkDesk-Android-0.6.46-debug.apk**，可覆盖安装同签名的 0.6.45。配合 [Windows 0.6.83](https://github.com/Haden2007/LinkDesk/releases/tag/v0.6.83) 测试。

1. 电脑打开「远程连接 → 邀请连接 → 语音与麦克风」，允许一次语音通话。授权限下一个连接，最长 5 分钟。
2. 手机在「远程协助」粘贴普通固定码后点「仅语音」，或从已保存固定码的电脑详情进入。按回车或点普通连接会发起远控。
3. 选择音频设备，点「发起语音通话」并允许麦克风权限。通话不传桌面，不开放键鼠、文件或剪贴板。静音期间本机仍读取并丢弃麦克风数据，挂断或退到后台会结束通话并释放设备。

**请只把固定码给可信设备。** 仅语音限制只适用于本次连接，固定码以后仍能用于远控。测试时建议各自使用自己的电脑。

固定码建连优先尝试 IPv4 / IPv6 直连，无法建立时自动尝试 iroh 备用连接。可在高级设置关闭。公共测试中继可能看到连接元数据，传输内容保持加密。此功能不负责迁移已建立的会话，不支持手动 iroh 实验码。

已在 Android 15 x86_64 模拟器上验证覆盖更新、双向合成语音、拒接和强制中继。未使用真实麦克风或扬声器，实际音质、回声和设备兼容性待真机反馈。Android 6 或更高版本可选择音频设备。

## 构建

沿用 [0.6.45 构建步骤](Android-0.6.45.md)。另需 Rust 工具链及四个目标。在 android 目录运行以下命令，并给原 Gradle 命令增加参数 "-PlinkdeskIrohLibs=$iroh"。校验脚本的 --previous 改为上版 0.6.45 APK。

    rustup target add aarch64-linux-android armv7-linux-androideabi i686-linux-android x86_64-linux-android
    $iroh = Join-Path $PWD 'build/iroh-jni'
    .\Build-Iroh.ps1 -Ndk $ndk -Output $iroh

发布 APK 校验覆盖四种 ABI 的原生组件、可执行入口、17 个 JNI 方法及升级签名。模拟器离线测试不使用真实账户或设备权限，在线合成帧测试需要独立的临时测试端。
