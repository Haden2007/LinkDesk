# LinkDesk 自建私有网络

Headscale 负责设备注册和连接协调。设备能直连时走点对点，打不通时由同一服务器上的 DERP 转发加密流量。默认策略仅允许同一 Headscale 用户的未标记设备访问彼此的串流端口。被控电脑的管理页端口 `47990` 不在策略内。

## 部署

1. 准备一台带公网 IPv4 的 Linux 主机、指向该地址的域名和 Docker Compose。开放 `80/TCP`、`443/TCP` 和 `3478/UDP`。被控电脑的串流端口通过私有网络访问。
2. 将 `.env.example` 复制为 `.env`，填写实际域名和公网 IPv4。在本目录运行 `docker compose up -d`。Caddy 使用该域名签发 HTTPS 证书。确认 `https://你的域名/health` 返回通过。
3. 运行 `docker compose exec headscale headscale users create linkdesk`。在电脑上执行 `tailscale login --login-server https://你的域名`。在 Android 的 Tailscale 登录选项中选择自定义服务器并填写相同地址。在 Headscale 上将两台设备注册到同一个用户。
4. 将被控电脑的私有 IPv4 地址添加到控制端的 LinkDesk。首次连接在被控电脑输入 PIN。用移动数据测试异地连接。在控制端查看 Tailscale 状态可分辨直连和中继。

目前 Windows 和 Android 仍使用 Tailscale 客户端加入自建网络。Headscale 用户只管理设备权限。LinkDesk 里的设备 ID、连接码和账号设备列表需要客户端对接后才能使用。

[Headscale 部署要求](https://headscale.net/stable/setup/requirements/) · [设备注册](https://headscale.net/stable/ref/registration/) · [Android 自定义服务器](https://headscale.net/stable/usage/connect/android/) · [自建 DERP](https://headscale.net/stable/ref/derp/)
