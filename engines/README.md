# Windows 串流组件源码补丁

| 补丁 | 上游版本 | 验证状态 |
| --- | --- | --- |
| `windows-client-branding.patch` | Moonlight Qt `v6.2.0`，`de2467e433821664cdd2224aad8c89a625be1ad9` | 使用 Qt 6.11.2 和 MSVC 编译出 `LinkDeskStream.exe` |
| `windows-host-branding.patch` | Sunshine `v2026.914.233613`，`63d35f702ee9e362e43263742981836ec0710384` | 使用 UCRT64 编译，关闭托盘组件。本机以软件编码启动并验证了串流服务探测 |

在相应版本的干净源码目录运行 `git apply --check <补丁路径>` 和 `git apply <补丁路径>`，然后依照各项目的 Windows 构建说明编译。保留上游许可证、署名及再分发所需的对应源码。LinkDesk 0.6.0 Windows 自建中继预览安装包集成了这两个组件。

Windows IPv4 直连包需要在客户端品牌补丁之后应用 `windows-client-direct.patch`，再重新编译客户端。直连客户端通过回环地址连接本地转发组件。端口转换只对直连启动的客户端生效。使用 `installer/Build-Direct.ps1` 将重新编译的客户端、预置引擎和 `tools/p2p` 打入 MSI。

[Moonlight Qt 源码](https://github.com/moonlight-stream/moonlight-qt/tree/v6.2.0) · [Sunshine 源码](https://github.com/SunshineStream/Sunshine/tree/v2026.914.233613)
