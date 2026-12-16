# LinkDesk 网络与串流对照记录

本轮以 [Remote Control](https://github.com/Peteroooooooo/remote-control/tree/2b1653cd3167e2c5cb237cfe25ae1d851bd3a319) 的选路、诊断和视频传输为参考。保留 LinkDesk 现有的 Sunshine、Moonlight、ICE 和 QUIC 实现。

## 已验证范围

| 项目 | 实现及验证 | 边界 |
| --- | --- | --- |
| 鸿蒙 0.1.66 内测版 | 桌面图标复用 Windows ICO 中的 256 × 256 PNG。MatePad 从 0.1.65 覆盖安装，已配对电脑仍可发现 | 只在一台 API 26 平板上验证 |
| VPN 共存 | 原生 VPN 开启，分应用排除 LinkDesk 后，设备页「诊断」报告 Wi-Fi 默认接口、IPv4 和公网 IPv6 地址。观察到两次首次发现耗时分别为 1345 ms 和 3126 ms | 这是首次确认在线所用时间，不代表串流延迟。接口名称不能证明每个套接字的实际出口 |
| 重新发现 | 回到设备页或网络切换后，1.2 秒时对仍离线的已配对局域网设备补查一次。固定邀请保留独立退避。页面离开时取消计时器 | 需要在不同 Wi-Fi、热点之间复测，统计成功率和耗时分位数 |
| 双栈备用线路 | 双栈主机优先 IPv6 时用 IPv4 客户端连接，反向使用 IPv6 客户端连接。两端同时核对 ICE 路径，两个方向各通过两次 | 同机双端测试，不代表跨公网打洞成功率 |
| 电脑端重连 | Windows 0.6.65 本机双进程，固定邀请 IPv6 链路本地地址和手动 IPv4 各重连两轮，回读同一串流主机标识 | 仅验证连接与服务响应。0.6.66 MSI 已构建并核对版本，待可中断的本机部署窗口 |

## 后续验收顺序

1. 对照 [移动端诊断](https://github.com/Peteroooooooo/remote-control/blob/main/crates/rc-mobile/src/doctor.rs) 和 [路径评分](https://github.com/Peteroooooooo/remote-control/blob/main/crates/rc-net/src/select.rs)，将默认网络、信令可达性、实际媒体路径分别显示。先采集两端 RTT、丢包和切换次数，再确定是否换路。保留固定邀请与设备身份校验。
2. 对照 [分包调度](https://github.com/Peteroooooooo/remote-control/blob/main/crates/rc-stream/src/pacer.rs)，以相同运动片段和画质做分组发送对照。先测现有 Sunshine 发送节奏与 QUIC 队列，避免叠加限速。记录实显帧率、最长断帧、输入至画面反馈中位数和 P95。
3. 对照 [码率及纠错控制](https://github.com/Peteroooooooo/remote-control/blob/main/crates/rc-stream/src/rate.rs)，分开模拟随机丢包、连续丢包和带宽不足。比较有效码率、丢帧和恢复时间，避免拥塞时额外增加冗余。
4. 在两台物理电脑间交换主控和被控角色，验证重开、断网恢复、文件续传、键鼠释放与断线清理。不得用本机双进程结果替代异地两机验证。

测试报告仅记录汇总结果。不要记录订阅地址、节点凭据、设备标识或连接码。
