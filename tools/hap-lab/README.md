# LinkDesk 鸿蒙本机调试验证

内测版支持平板确认单次安装请求。电脑上的华为 SDK 必须已经能连接目标平板。LinkDesk 的独立加密会话只交换包名、版本码、SHA-256、一次性挑战和处理结果。该会话不转发 HDC，不接收远端提供的文件路径、主机、端口或命令。外地仅有 LinkDesk 远控连接时，尚不能部署本地 HAP。

## MatePad 实机验证

2026-12-14，使用用户已开启无线调试的 MatePad。测试没有修改 Windows 防火墙、常用配对信令、平板系统授权或系统调试开关。

| 环节 | 结果 |
| --- | --- |
| 首次引入内测版 | USB 从 159 原位更新到 160。旧客户端没有安装确认页面，不能自行引入新功能 |
| 普通应用本机检查 | 160 收到 4 字节正对照，关闭监听后得到 2301115。连接平板无线调试端口时，回环耗时 9 ms，自己的 Wi-Fi IPv4 耗时 14 ms。被动接收均为 0 字节 |
| 电脑直连 | 电脑对该 Wi-Fi 地址的 HDC tconn 失败，同一端口单次 TCP 测试在 2.3 秒内未连通。未据此判断具体拦截位置 |
| 系统调试授权 | 通过官方 HDC 的 USB fport 对照实验，电脑只监听回环，随后 tconn 握手成功。两种连接读取的设备标识相同 |
| 实际安装 | 经上述 USB 对照路径完成 160 → 161 → 162 → 165，逐次回读版本、UID、首次安装时间。每轮撤销临时连接，最终 HDC 无转发条目 |
| 独立诊断包 | 该签名没有覆盖 MatePad，系统曾返回 9568423。新增签名名单预检已在传输前拦截。原有诊断应用保留 |
| 信令 | 162 的局域网邀请尝试两次均未完成。当前私有 Pages 服务只允许预注册固定邮箱，临时请求返回 404。165 的安装确认改用临时 ICE 交换，不占用正式远控邮箱 |
| 真实确认通道 | 165 和 Windows 0.6.66 的独立帮助程序经 ICE 和双向证书固定的 QUIC 建连。测试脚本经 USB 代填两端临时码，核对无密钥样包信息。平板确认后电脑收到匹配摘要，模拟拒绝后平板显示未确认。第二次返回上一页，电脑在 3.5 秒检查窗口内退出。此测试未执行安装 |
| 未验证 | 真机批准后通过同一流程成功安装另一应用、异地无 USB 安装和主远控会话内复用。安装自己会使客户端退出，不建议在唯一可用的远控设备上测试自更新 |

## 仅限内部使用

1. 使用 PowerShell 7.2 以上。电脑指定一台已授权的 USB 平板，或已经连接且已单独核对设备标识摘要的本机回环目标。脚本不建立调试网络连接。不要通过局域网或公网公开调试服务。
2. 电脑调用下方脚本。先加 `-WhatIf` 检查。需要安装时移除该参数，在私人终端运行。临时码属于本次会话，避免录屏、日志或公开分享。
3. 在 165 内测版的“我的 → 设置 → 关于”连续点五次说明区，在开发者选项中进入“确认电脑安装请求”。输入电脑产生的 LD4-O- 邀请，长按复制 LD4-A- 确认码并在电脑输入。两端核对包名、版本和摘要，确认后才允许本地 SDK 开始。会话总计 90 秒，首次使用、取消、超时或断线后需要重新发起。
4. 退出确认页会撤销请求。若系统已开始安装，取消不能回滚已提交的系统操作。请重新读取实际安装版本。此版本无自动重试或卸载逻辑。

```powershell
# 变量使用自己设备和已签名测试包的信息，避免指向含私人凭据的应用
.\Start-HapReview.ps1 -Studio $studio -Target $usb -Hap $signedHap -Bundle $bundle -VersionCode $code -Direct $helper -WhatIf
.\Test-DeviceGuards.ps1 -Studio $studio -Usb $usb -InstalledHap $installedHap -InstalledCode 165
# 仅用于 USB 对照测试，目标限定为 LinkDesk 自己的更高版本
.\Test-DeviceInstall.ps1 -Studio $studio -Usb $usb -WirelessPort $port -Hap $signedHap -VersionCode $code -WhatIf
```

构建 165 时先创建空的原生库输出目录，通过 `harmonyos/scripts/Build-Direct.ps1 -Go $go -NativeSdk $native -Project $output` 编译，再调用 `Build-Internal.ps1 -Studio $studio -Stage $newStage -Code 165 -ReviewNative $output`。仅内测构建开启 LINKDESK_HAP_REVIEW。用常规私有签名流程在本机完成签名。Windows 的 hap-review 角色由脚本启动，安装包未新增主窗口按钮。

在 tools/p2p 下运行 `go test . -run '^TestHap'`。设定 `LINKDESK_TEST_REVIEW_ICE=1` 可额外启用实际网卡的单机双端测试。不要把此结果视为跨网安装验收。

## 2026-12-14 的验证记录

| 检查 | 结果 |
| --- | --- |
| DevEco 模拟器 | HarmonyOS 7.0.0.107，API 26，x86_64。独立应用权限等级为 normal |
| 回环正对照 | 应用在 127.0.0.1 的临时端口收到 4 字节 TEST |
| 关闭后负对照 | 再次连接返回 2301115。系统监听列表恢复到初始状态 |
| 模拟器 5555 | Windows 侧 HDC 在线。应用内回环及本机 Ethernet 连接均返回 2301115。系统没有分配 Wi-Fi IPv4 |
| 应用切后台 | 检查中按 Home，恢复后显示已停止，无新增监听或 HDC 转发 |
| 签名覆盖安装 | 在已连通的模拟器上使用 com.linkdesk.icediag，1.0.1 升至 1.0.2。版本码从 1000001 升至 1000002，首次安装时间和 UID 不变 |
| 失败保护 | 离线、包名不符、版本不符、同版、降级和未签名包都被拒绝 |
| LinkDesk 内测构建 | com.linkdesk.remote 0.1.60（160），ARM64。SDK 验签通过，HAP 和 APP 内核对了路由、权限、版本和原生库。没有在 x86 模拟器运行 ARM64 客户端 |

华为 [HDC 文档](https://developer.huawei.com/consumer/cn/doc/harmonyOS-guides/hdc/) 的 E001300 说明模拟器不支持 tmode。Windows 的模拟器入口不能代替平板无线调试监听。网状网络可达也不能证明平板上的普通应用可以访问该服务。

## 无 USB 时的验证路线

使用单独的 LinkDesk 内部邀请测试，不向同学组分发诊断版。通过[华为 AppTest 内部测试](https://developer.huawei.com/consumer/cn/doc/App/agc-help-invite-test-faq-0000002363660365/)分发前，需完成测试发布签名，确认使用的华为账号拥有该应用权限。调试签名的 HAP 和未签名的 APP 都不能直接作为 AppTest 邀请提供给他人。原客户端若为本地调试签名，能否原位更新取决于系统对签名和版本的校验。遇到冲突应停止，保留原客户端和配对记录。

1. 先准备独立的恢复方式。安装或覆盖 LinkDesk 本身会中断该客户端的会话。
2. 内测版进入设置的“关于”，连续点五次说明区域，选择“本机无线调试连接检查”。留空先测正负对照。
3. 仅在用户主动打开本机系统无线调试后，输入系统当前显示的端口。161 起默认仅回环，可选对照系统返回的本机 Wi-Fi 或以太网 IPv4。不允许输入任意主机，不扫描端口，不发送 HDC 指令，不保存接收内容。单次检查最多 7 秒，退到后台或点停止会取消。
4. 关闭系统无线调试，用相同端口复测。至少重复两轮，端口变化时以本次显示值为准。记录系统版本、对照结果、连接状态和收字节数即可，不要记录设备标识、凭据或握手内容。
5. 只有开关状态与结果一致、且系统授权链可用时，才继续设计限时部署。只出现 TCP OK 不足以判定 HDC 可用。不得将调试口加入串流端口表，也不要在 LAN、虚拟网或公网监听调试代理。

## 本地复测

使用 PowerShell 7.2 以上。Studio 指向 DevEco Studio 安装目录。独立测试包使用已有、独立的 LinkDeskIceProbe 调试工程作为签名来源，输出位置应为私有的本地目录。不要选择其他业务应用作为测试工程。测试前确保模拟器上没有需要保留的同包名应用。

```powershell
$studio = Read-Host 'DevEco Studio 安装目录'
$diag = Read-Host 'LinkDeskIceProbe 签名工程目录'
$out = Read-Host '私有测试输出目录'
$target = '127.0.0.1:5555'
foreach ($n in 1,2) {
    .\Build.ps1 -Studio $studio -DiagnosticProject $diag -OutputDirectory $out -Revision $n
    .\Install-VerifiedHap.ps1 -Studio $studio -Target $target -Bundle com.linkdesk.icediag -Hap "$out\LinkDeskLab-$n.hap" -VersionCode (1000000 + $n)
}
.\Test-Guards.ps1 -Studio $studio -OutputDirectory $out -Emulator $target
```

安装脚本只接受已经通过 HDC 连接的指定 USB 设备或回环目标。它会读取包清单，调用本机 SDK 验签，校验目标和版本，安装后回读系统信息。使用 `-WhatIf` 可以只做预检。出现超时须先回读版本，脚本不会自动重试、卸载应用或选择另一台设备。

需要构建带检查页面的独立 LinkDesk 变体时，运行 `Build-Internal.ps1 -Studio $studio -Stage $newStage`。目标必须为新目录。该脚本只准备未签名的内部 APP，不改动常规发布版。签名步骤在私有的 DevEco 工程中完成，不要把签名配置或密钥提交到源代码仓库。
