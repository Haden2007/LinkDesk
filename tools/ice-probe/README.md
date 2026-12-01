# LinkDesk UDP 打洞验证

这个小工具用 Pion ICE 测试两个已知设备之间能否建立直接 UDP 通道。默认使用 Cloudflare 的公开 STUN 服务发现公网映射。两端手动交换一次 ICE 参数，所以测试无需自建信令或中继，也不会传输桌面内容。参数文件包含临时凭据，只交给参与测试的设备。

在两个终端分别运行以下命令。两端保留进程，并把本机生成的 JSON 文件复制到对方指定的 `-in` 路径。每次测试使用新文件名。

```powershell
.LinkDesk-ICE-Probe-Windows.exe -role offer -out pc.json -in peer.json
.LinkDesk-ICE-Probe-Windows.exe -role answer -out peer.json -in pc.json
```

两端显示 `Direct UDP round trip verified`，表示探测数据从一端到达另一端并返回。如果双方都在同一个 Wi-Fi 里，这只能验证本地直连。要验证家庭网络到手机流量之间的打洞，手机需要关闭 Wi-Fi，保留移动数据。Android 的 arm64 测试程序可通过 ADB 启动，USB 仅用于交换文件。
