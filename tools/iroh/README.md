# LinkDesk Windows 与鸿蒙 iroh 实验

## 使用

Windows 需安装 0.6.79 或更高版本。鸿蒙使用带 iroh 的 0.1.91 内测包，在「远程协助」粘贴实验码。被控端开启「允许被控」，从「远程连接 → iroh 实验」复制临时实验码，控制端在「连接其他电脑」粘贴并连接。保持邀请窗口打开。点击「结束实验」或关闭邀请窗口会终止实验进程。原有的固定邀请独立运行，结束实验不会撤销它。

实验码以 LD-I1- 开头。码内有网络地址、临时公钥和访问凭证，请勿发到日志、群聊或工单。未使用的码 10 分钟后失效，已建立的会话不受这个期限限制。断开后需要重新发码。需要固定配对、文件或剪贴板时使用原「邀请连接」。两条路径不会自动互换凭证。

## 实现

- 入口是 MainWindow.Iroh.cs。控制端按前缀选择 LinkDeskIroh.exe 或 LinkDeskDirect.exe。两个组件均从标准输入读码，使用原串流引擎和画质设置。
- Rust 组件使用 iroh 1.7.0 的 Minimal 预设、内置公共节点和临时密钥，不使用 LinkDesk 共享信令。生成邀请时最多等公共节点 1.8 秒，仍不可用则使用可用的 IP 地址。此时远程网络可能无法打洞。无可用路径时应尝试原连接。
- 邀请带 24 字节随机凭证，主控用其对本次 TLS 连接的导出密钥做 HMAC。被控端验证后才交给桌面转发。校验和只用于检查复制错误。两端确认选中 IP 路径后移除已配置的公共节点，双方确认后开始转发，失去直连时中止实验。
- 只转发预设回环端口。TCP 为 47989、47984、48010，UDP 为 47998、47999、48000、48002。控制端使用已有的本地端口组及备用组。实验不提供通用端口代理。应用退出或管道关闭时会通知对端断开。
- 当前实现没有移植原 Go 通道的视频发送节奏控制和过期帧筛选。不能将建立连接更快等同于播放帧率更高或端到端操作延迟更低。

## 构建和测试

鸿蒙 ARM64 内测构建使用 PowerShell 7.2、DevEco Studio 和 Rust MSVC。先执行 rustup target add aarch64-unknown-linux-ohos。在 tools/hap-lab/Build-Internal.ps1 原有参数上加 -Iroh 即可从 Cargo.lock 构建动态库。也可以直接执行 Build-Harmony.ps1 -Studio <DevEco目录> -Output <工程目录>\entry\libs\arm64-v8a 后构建应用。该库必须与原生 liblinkdesk_direct.so 同时存在。鸿蒙在 127.0.0.2 使用标准端口，Windows 仍使用原端口偏移。LD-I1- 是单次实验邀请，不保存为固定重连码。详见 [MatePad 实测](../../docs/LinkDesk-0.6.80.md)。

使用 Windows x64、Rust MSVC、Visual C++ 和 Python 3.10+。在本目录执行以下命令。

```powershell
cargo test --release --locked
cargo clippy --release --all-targets --locked -- -D warnings
python compare.py --rounds 4 --samples 30 --check-lifetime
```

最后一条使用已安装的软件。先打开被控服务，确保没有其他本机主控占用回环端口。它会访问生产信令和 iroh 公共节点。测试进程每轮生成全新邀请，交替启动两种通道，检查返回的设备身份，再测 HTTP 请求和带随机标记的 UDP 回环。第四个 UDP 通道仅在本机回环端口 48002 可独占时可测。不会启动音视频客户端。控制台不打印邀请和设备身份。两种通道均使用临时凭证，测试结束后释放进程。

这些测试覆盖单机双进程，无法代替异地 NAT 穿透、持续高负载视频、实际显示帧率和键鼠响应测试。
