# Windows 串流组件源码补丁

| 补丁 | 上游版本 | 验证状态 |
| --- | --- | --- |
| `windows-client-branding.patch` | Moonlight Qt `v6.2.0`，`de2467e433821664cdd2224aad8c89a625be1ad9` | 使用 Qt 6.11.2 和 MSVC 编译出 `LinkDeskStream.exe` |
| `windows-host-branding.patch` | Sunshine `v2026.914.233613`，`63d35f702ee9e362e43263742981836ec0710384` | 使用 UCRT64 编译，关闭托盘组件。本机以软件编码启动并验证了串流服务探测 |

在相应版本的干净源码目录运行 `git apply --check <补丁路径>` 和 `git apply <补丁路径>`，然后依照各项目的 Windows 构建说明编译。保留上游许可证、署名及再分发所需的对应源码。LinkDesk 0.6.0 Windows 自建中继预览安装包集成了这两个组件。

Windows IPv4 直连包需要在客户端品牌补丁之后应用 `windows-client-direct.patch`，再重新编译客户端。直连客户端通过回环地址连接本地转发组件。端口转换只对直连启动的客户端生效。使用 `installer/Build-Direct.ps1` 将重新编译的客户端、预置引擎和 `tools/p2p` 打入 MSI。

[Moonlight Qt 源码](https://github.com/moonlight-stream/moonlight-qt/tree/v6.2.0) · [Sunshine 源码](https://github.com/SunshineStream/Sunshine/tree/v2026.914.233613)

Windows 0.6.38 的主机在原有批次发送时序下，按每个纠错块剩余的容量分配恢复包。在已应用主机补丁的同一 Sunshine 源码目录执行 `git apply <补丁目录>/windows-host-video-transport.patch`，重新编译 `sunshine.exe`，放入传给 `Build-Direct.ps1 -HostPackage` 的目录。`test_sunshine --gtest_filter=VideoPacketization.*` 可验证协议边界和丢包恢复。

Windows 0.6.42 继续应用 `windows-host-burst-protection.patch`。120 FPS 客户端协商每块至少两个纠错包并支持逐帧 FEC 反馈时，主机根据最近的短时丢包，提高后续小帧的纠错能力。增强窗口为 480 帧，只覆盖含 6～9 个数据包的单块视频帧，每帧最多增加两个纠错包。窗口结束后至少间隔 480 帧才可再次触发。上述测试命令也覆盖反馈解析、序号回绕和窗口到期。

Windows 0.6.43 使用与本机已验证的 0.6.41 相同的主机编码程序和纠错配置。构建此版本时，主机应用截至 `windows-host-video-transport.patch` 的补丁。新的普通视频帧起发期限实现在 `tools/p2p/forward.go`，由 Windows 直连转发进程执行。

构建 Windows 0.6.63 的主机时，在上述主机补丁基础上应用 `windows-host-qsv-high-refresh.patch`。120 FPS 及以上的 Quick Sync HEVC 串流会在自动模式下尝试 `veryfast`，手动设置的预设优先。
