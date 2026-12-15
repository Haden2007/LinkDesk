# LinkDesk 浏览器预览版

Windows 接收端分享主显示器。控制端用浏览器打开邀请，可以全屏查看画面，用键盘和鼠标操作。没有外接键盘时，点「输入文字」，即可通过手机或平板的输入法发送文字。WebRTC 默认采集 30 FPS，按原始比例缩放，默认宽度上限为 1280 像素。网页会显示实际分辨率、帧率和连接类型，WebRTC 会额外显示网络 RTT。

## 本机使用

在 Windows 被控电脑上打开 `Start-LinkDesk-Browser-Local.cmd`，用 Chrome 或 Edge 打开终端输出的邀请链接，再点「连接」。按终端里的 `Ctrl+C` 停止接收。邀请允许在生成后 30 分钟内建立或重建会话，同一时刻只接受一个浏览器。

可直接在终端启动接收端。`ffmpeg.exe` 需要提供 `gdigrab` 和 `h264_mf`，可以放在接收端旁边、加入 PATH，或用 `-ffmpeg` 传入路径。如果你使用来路明确的共享版 FFmpeg，请保留它同目录所需的 DLL。

```powershell
.\LinkDesk-Browser-Preview.exe -ffmpeg 'C:\Tools\FFmpeg\bin\ffmpeg.exe'
```

## Cloudflare 临时公网入口

Windows 上打开 `Start-LinkDesk-Browser-Cloudflare.cmd`，把终端打印的公网邀请发送给自己的控制设备。链接本身有控制权限，关闭接收端即可结束本次邀请。Cloudflare 临时地址随进程停止而失效，下次开启会生成新地址。该服务面向临时测试。 [Cloudflare Quick Tunnels](https://developers.cloudflare.com/tunnel/get-started/quick-tunnels/)

也可以从 [Cloudflare 官方下载页](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/downloads/) 取得 `cloudflared` 后单独启动。

```powershell
.\LinkDesk-Browser-Preview.exe -ffmpeg 'C:\Tools\FFmpeg\bin\ffmpeg.exe' -quick-tunnel 'C:\Tools\cloudflared.exe'
```

自动模式优先尝试 WebRTC。媒体直连失败时，有完整邀请的浏览器可以自动切到 HTTPS 兼容模式。也可以在连接前手动选兼容模式。兼容模式使用 WebSocket，按原比例发送最多 960 像素宽、12 帧每秒的 JPEG 画面，并收发键鼠输入。兼容模式用邀请里的独立密钥保护画面和键鼠数据，浏览器需要支持 WebSocket 和 Web Crypto。

若配置了 TURN，WebRTC 可以使用该中继。接收端从 `LINKDESK_BROWSER_TURN_URL`、`LINKDESK_BROWSER_TURN_USERNAME` 和 `LINKDESK_BROWSER_TURN_CREDENTIAL` 读取临时凭据，并在验证邀请后交给浏览器。Cloudflare 隧道注册遇到网络问题时，可以试用接收端参数 `-tunnel-protocol http2`。 [Cloudflare WebSocket 文档](https://developers.cloudflare.com/network/websockets/)

## 从源码构建

在 Windows 安装 Go 1.25 或更新版本，运行 `Build-Preview.ps1`。可选参数 `-FfmpegPath` 和 `-CloudflaredPath` 用于生成引用当前电脑依赖位置的启动脚本。重建产物默认保存到项目的 `dist` 目录。
