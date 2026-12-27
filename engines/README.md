# Windows 串流组件源码补丁

| 补丁 | 上游版本 | 验证状态 |
| --- | --- | --- |
| `windows-client-branding.patch` | Moonlight Qt `v6.2.0`，`de2467e433821664cdd2224aad8c89a625be1ad9` | 使用 Qt 6.11.2 和 MSVC 编译出 `LinkDeskStream.exe` |
| `windows-host-branding.patch` | Sunshine `v2026.914.233613`，`63d35f702ee9e362e43263742981836ec0710384` | 使用 UCRT64 编译，关闭托盘组件。本机以软件编码启动并验证了串流服务探测 |

在相应版本的干净源码目录运行 `git apply --check <补丁路径>` 和 `git apply <补丁路径>`，然后依照各项目的 Windows 构建说明编译。保留上游许可证、署名及再分发所需的对应源码。LinkDesk 0.6.0 Windows 自建中继预览安装包集成了这两个组件。

Windows IPv4 直连包需要在客户端品牌补丁之后应用 `windows-client-direct.patch`，再重新编译客户端。直连客户端通过回环地址连接本地转发组件。端口转换只对直连启动的客户端生效。使用 `installer/Build-Direct.ps1` 将重新编译的客户端、预置引擎和 `tools/p2p` 打入 MSI。

Windows 仅观看版在品牌和直连补丁之后依次应用 `windows-client-adaptive-rate.patch` 与 `windows-client-view-only.patch`。保留原始构建目录，使用独立的源码副本和输出目录。详见[仅观看的权限边界、构建与输入验证](../docs/Windows-ViewOnly.md)。

[Moonlight Qt 源码](https://github.com/moonlight-stream/moonlight-qt/tree/v6.2.0) · [Sunshine 源码](https://github.com/SunshineStream/Sunshine/tree/v2026.914.233613)

Windows 0.6.38 的主机在原有批次发送时序下，按每个纠错块剩余的容量分配恢复包。在已应用主机补丁的同一 Sunshine 源码目录执行 `git apply <补丁目录>/windows-host-video-transport.patch`，重新编译 `sunshine.exe`，放入传给 `Build-Direct.ps1 -HostPackage` 的目录。`test_sunshine --gtest_filter=VideoPacketization.*` 可验证协议边界和丢包恢复。

Windows 0.6.42 继续应用 `windows-host-burst-protection.patch`。120 FPS 客户端协商每块至少两个纠错包并支持逐帧 FEC 反馈时，主机根据最近的短时丢包，提高后续小帧的纠错能力。增强窗口为 480 帧，只覆盖含 6～9 个数据包的单块视频帧，每帧最多增加两个纠错包。窗口结束后至少间隔 480 帧才可再次触发。上述测试命令也覆盖反馈解析、序号回绕和窗口到期。

Windows 0.6.43 使用与本机已验证的 0.6.41 相同的主机编码程序和纠错配置。构建此版本时，主机应用截至 `windows-host-video-transport.patch` 的补丁。新的普通视频帧起发期限实现在 `tools/p2p/forward.go`，由 Windows 直连转发进程执行。

构建 Windows 0.6.63 的主机时，在上述主机补丁基础上应用 `windows-host-qsv-high-refresh.patch`。120 FPS 及以上的 Quick Sync HEVC 串流会在自动模式下尝试 `veryfast`，手动设置的预设优先。

构建 Windows 0.6.68 主机时，按顺序应用 `windows-host-branding.patch`、`windows-host-video-transport.patch`、`windows-host-burst-protection.patch`、`windows-host-qsv-high-refresh.patch` 和 `windows-host-adaptive-rate.patch`。最后一个补丁依赖逐帧纠错反馈，客户端需主动请求动态码率。详见[适用范围与验证记录](../docs/LinkDesk-0.6.68.md)。

从 Windows 0.6.81 起，在上述补丁之后应用 `windows-host-loopback.patch`。当回环串流所需的 TCP 或 UDP 端口被占用或被 Windows 保留时，主机会试用内置备用端口组。配套的桌面程序、原生直连和 iroh 都从主机目录的 `linkdesk-stream.port` 读取允许的本地端口组。安装时请一并更新这些组件。标准端口可用时仍优先使用标准端口，远端串流协议中的端口号保持不变。用 `tools/stream-routes/Test-HostRoute.ps1` 验证读取规则，用 `tools/stream-routes/check-engine.py` 验证主机实际监听和端口冲突时的回退。

然后应用 `windows-host-repeat-pairing.patch`。同一设备使用临时连接或切换通道时，主机仍会执行完整的配对校验。校验通过后，如果只有一条匹配且已启用的设备记录，就沿用原记录。已禁用、重复或缺少标识的记录会被拒绝，安装和升级均不改写旧记录。可用 C++17 编译 `tools/stream-routes/repeat-pairing.cpp`，将应用过补丁的主机源码 `src` 目录加入头文件搜索路径。

在支持 Intel Quick Sync HEVC 的 Windows 电脑上，将 MinGW UCRT64 的 bin 目录加入 PATH，在项目根目录执行以下脚本。HostSource 指向应用补丁后的主机源码，Ffmpeg 指向含 include 和 lib 的主机构建依赖目录。脚本运行反馈逻辑测试和合成视频编码测试，不采集桌面。

```powershell
.\tools\video-lab\Test-QuickSync.ps1 -HostSource $hostSource -Ffmpeg $ffmpegRoot -Compiler g++.exe
```
