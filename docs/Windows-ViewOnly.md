# Windows 仅观看

在「远程连接」粘贴对方的连接码后点「仅观看」。也可以从「全部设备」、设备详情、托盘的「输入连接码」或自建中继选择「仅观看」。普通的「连接」和「进入桌面」仍发起控制。首连沿用原有配对授权。

观看窗口标题显示当前模式。按 F11 切换全屏，按 Esc 关闭本地画面。直连窗口可再次打开观看画面。切换为控制前，请断开当前直连再连接。连接失败后在同一输入框按 Enter 重试会沿用刚才的观看选择。模式随本次会话结束，不写入设备设置。

## 权限边界

Windows 0.6.84、Android 0.6.48 和鸿蒙内测 0.1.101 的普通直连可在仅观看时发起双向通话。切到仅观看会保留通话，停止单向远程麦克风转发。仅观看不会自动打开麦克风。

这是主控端主动选择的观看模式。接收方分享的连接码仍具有原有权限，持码人可以断开后另行发起控制。需要强制限制第三方时，请勿把可控制的邀请当作只读凭据分发。

- 观看进程仅请求 Desktop，保持主机本地播放设置，不请求游戏优化或手柄。其他应用已占用主机时，观看进程不会关闭该应用。退出时也不会发送退出应用命令。
- 观看会话不创建 SDL 输入处理对象，跳过捕获、触摸、外设和反馈事件。底层不启动输入发送线程，不连接旧版输入端口，不发送手柄握手或唤醒鼠标移动。窗口、解码、画面刷新与网络反馈正常使用。
- 主控直连时禁用文件队列自动续传、拖放、剪贴板等操作。观看进程不会成为本机 AI 协作的输入目标。配对、媒体协商和连接保活仍然需要双向通信。
- 客户端先检查内置串流程序的功能标记，再传递 `--view-only` 和仅对该进程生效的 `LINKDESK_REQUIRE_VIEW_ONLY=1`。不支持该模式、缺少参数或请求其他应用时会停止启动。功能标记仅用于版本兼容检查。

## 构建与回退

使用 Moonlight Qt `v6.2.0` 的完整源码和递归子模块。Qt 主仓库提交为 `de2467e433821664cdd2224aad8c89a625be1ad9`，moonlight-common-c 提交为 `f900dd4767759c7b9d0e93bcea666b55c69ea62f`。准备独立源码和空构建目录，保留原来的串流组件以及已安装版本。使用 MSVC x64 开发者环境，Qt 6.11.2 的 qmake 在 PATH 中。以下 PowerShell 从 LinkDesk 项目根目录运行，事先将 `$source` 和 `$build` 设置为两个绝对路径。

```powershell
foreach ($name in 'branding','direct','adaptive-rate','view-only') {
    $patch = (Resolve-Path "engines/windows-client-$name.patch").Path
    git -C $source apply --check $patch
    if ($LASTEXITCODE) { throw "Cannot apply $name" }
    git -C $source apply $patch
    if ($LASTEXITCODE) { throw "Failed to apply $name" }
}
Push-Location $build
try {
    qmake "$source/moonlight-qt.pro" CONFIG+=release CONFIG-=debug
    if ($LASTEXITCODE) { throw 'qmake failed' }
    nmake /nologo release
    if ($LASTEXITCODE) { throw 'nmake failed' }
} finally { Pop-Location }
./tools/Test-WindowsViewOnly.ps1 -ClientSource $source -ClientBuild $build
```

将 `$build\app\release\LinkDeskStream.exe` 传给 `installer/Build-Direct.ps1` 的 `-PatchedStreamer`。原来配套的 `-EnginePackage` 应包含完整的 stream 和 relay 目录。先给构建命令附加 `-ValidateOnly`，检查输入后立即返回。检查通过再去掉此参数构建 MSI。所有运行时插件使用与所带 Qt 库配套的版本，尤其要保留 Windows 平台、TLS 和 SDL3 组件。

回退时使用保留的旧版完整安装包，避免混搭动态库。若新界面遇到缺少功能标记的旧内核，普通控制仍可用，观看入口会说明需要完整更新。

## 验证

- 从上游原版按上述顺序重放四份补丁，逐文件比对 56 个涉及的文件。
- `Test-WindowsViewOnly.ps1` 链接真实的 `moonlight-common-c.lib`，交替模拟旧版与当前输入路径，循环启动和清理 100 次。2,200 次输入调用全部返回未启动状态 `-2`。覆盖唤醒移鼠、指针、按键、文字、双轴滚轮、笔、触摸以及手柄。
- 同一脚本用实际串流程序校验启动参数、动态码率、模式隔离、AI 授权和缺失组件时的行为。测试只检查参数与文件，不启动串流程序。
- 在独立的非交互式 Windows 桌面中另行验证 Qt 命令行。新版支持 `stream --view-only --help`，拒绝 `--no-view-only`、缺少受限参数和非 Desktop 目标。仅在运行时插件配套的环境中执行。测试没有实际连接第二台电脑，仍需双机验证画面、Esc 和 F11。
