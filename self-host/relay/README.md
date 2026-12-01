# LinkDesk 自建中继预览

这套配置使用开源 frp v0.72.0 转发串流所需的 TCP 和 UDP。Windows 版由 LinkDesk 自动管理中继组件，Android 版在应用内输入连接码。服务端只向公网开放一个带 TLS 的中继端口。设备的管理页没有加入转发规则。

## 部署与接入

1. 在有公网入口的 Linux 主机上安装 Docker Compose。让中继域名指向这台主机，并放行 `7000/TCP`。
2. 在本目录创建 `credentials`。将中继域名的完整 TLS 证书链和对应服务器私钥放入 `relay.crt` 和 `relay.key`。生成一份随机授权令牌保存为 `relay-token`，文件内只有令牌。保护该目录并只向自己的设备发令牌。
3. 在本目录运行 `docker compose up -d`。给 Windows 客户端提供信任的 CA 证书，填好 `relay.example.json` 后，在 LinkDesk 的「异地连接」中选择「导入中继配置」。Android 的「异地连接」接受同样的 `server`、`port` 和 `token`，用 `trustedCaPem` 字段放 CA 的 PEM 内容。客户端无需服务器私钥。
4. 在 Windows 被控电脑的「远程协助」启动内置被控服务，首次点「本机管理」创建本机管理凭据。在「异地连接」打开「使用连接码」，生成连接码。控制端输入该码，首次连接仍需被控电脑确认 PIN。停止共享会撤销当前连接码。

预览版使用自建中继传输流量。Windows MSI 包含串流、屏幕捕获和中继组件，被控服务为手动启动。当前还需要为设备配置服务器和授权令牌，设备账号与 P2P 优先路径尚未接入。

## 构建

- Windows 使用 frp v0.72.0 的 x64 发行文件 `frpc.exe`，校验发行 SHA-256 后放入应用的 `relay\LinkDeskRelay.exe`，并附上 Apache 2.0 许可证。应用的 `stream` 目录放入根据 [Windows 串流组件补丁](../../engines/README.md) 编译的 `LinkDeskStream.exe` 与对应运行库。WiX 构建时用 `RelayPreviewDir` 指向包含 `relay` 和 `stream` 的发布目录，用 `RelayHostDir` 指向被控端二进制、工具、运行库、静态资源与许可证目录。
- Android 使用 Go 1.26 和 NDK 29 编译同一标签的 `cmd/frpc`。设置 `GOOS=android`、`CGO_ENABLED=1`，为每种目标架构设置 `GOARCH` 和 NDK clang 目标。使用 `go build -tags noweb -trimpath -buildmode=pie -ldflags "-s -w -extldflags=-Wl,-z,max-page-size=16384" ./cmd/frpc`，将产物命名为 `liblinkdesk_relay.so`，按 ABI 存放在 `arm64-v8a` 和 `x86_64` 子目录。构建 APK 时用 `-PlinkdeskRelayLibs` 指定该父目录。

[frp v0.72.0 源码](https://github.com/fatedier/frp/tree/v0.72.0) · [TCP 和 UDP 私有代理](https://gofrp.org/en/docs/features/stcp-sudp/) · [TLS 配置](https://gofrp.org/en/docs/features/common/network/network-tls/)
