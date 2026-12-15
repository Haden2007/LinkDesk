using static LinkDesk.UiText;

namespace LinkDesk;

internal sealed partial class MainWindow
{
    private Panel BuildTutorialPage(Panel hostPage, Panel networkPage)
    {
        var cards = new TableLayoutPanel
        {
            AutoSize = true,
            AutoSizeMode = AutoSizeMode.GrowAndShrink,
            ColumnCount = 1,
            GrowStyle = TableLayoutPanelGrowStyle.AddRows,
            BackColor = Color.White,
            Padding = new Padding(18)
        };
        cards.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 100));

        void Section(string title, params string[] steps)
        {
            cards.Controls.Add(Heading(T(title), 14));
            foreach (var step in steps) cards.Controls.Add(Note(T(step)));
            cards.Controls.Add(Spacer(12));
        }

        Section("准备被控电脑",
            "在要控制的 Windows 电脑打开 LinkDesk，进入「远程协助」，开启接收连接。首次使用时，点「本机管理」设置被控端的管理凭据。");
        Section("电脑连电脑",
            "两端无法直接访问本机邀请端口时，在被控电脑「设置 → 共享信令」填写已部署的服务地址。生成新的固定设备邀请，主控输入 LD-F 码一次。两端只向信令服务交换连接参数，画面仍走 UDP 直连。",
            "未配置共享信令时，固定设备邀请使用被控电脑自己的地址。主控需要能访问该地址的 TCP 48108 端口。首次输入邀请并进入桌面，以后可从「全部设备」直接进入。",
            "两台电脑在同一个网络时，在主控电脑的「全部设备」中添加对方的本机地址，打开设备并选择「首次配对」。",
            "被控电脑在「异地连接 → 接收直连」生成 IPv4 邀请。主控电脑在「使用连接码」输入邀请，再点「连接对方」。");
        Section("手机连电脑",
            "手机和电脑连同一个 Wi-Fi 时，在 Android 版 LinkDesk 点「添加设备」，填写被控电脑的本机地址。",
            "在鸿蒙手机或平板的「我的设备」点加号，输入电脑生成的邀请。Android 用户可在首页点「输入连接码」。");
        Section("确认配对并进入桌面",
            "首次配对时，把主控端显示的 PIN 输入被控电脑的「远程协助 → 配对验证」。配对完成后，在主控端点「进入桌面」或「进入远程桌面」。",
            "LD4 邀请需要把主控端生成的确认码导入被控电脑，再点「确认连接」。配置信令服务后，LD-D 邀请会自动交换参数。");
        cards.Controls.Add(Row(Action(T("远程协助"), () => Navigate(hostPage)),
            Action(T("异地连接"), () => Navigate(networkPage), primary: true)));

        return Page(T("新手教程"), cards);
    }
}
