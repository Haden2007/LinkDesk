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
            "两台电脑在同一个网络时，在主控电脑的「全部设备」中添加对方的本机地址，打开设备并选择「首次配对」。",
            "两台电脑在不同网络时，都打开「异地连接 → 使用连接码」并导入中继配置。在被控端生成码，在主控端输入该码并点「用连接码配对」。");
        Section("手机连电脑",
            "手机和电脑连同一个 Wi-Fi 时，在 Android 版 LinkDesk 点「添加设备」，填写被控电脑的本机地址。",
            "手机用流量或另一处 Wi-Fi 时，在 Android 首页点「输入连接码」，粘贴被控电脑生成的码。首次使用还需粘贴管理员提供的中继配置。");
        Section("确认配对并进入桌面",
            "首次配对时，把主控端显示的 PIN 输入被控电脑的「远程协助 → 配对验证」。配对完成后，在主控端点「进入桌面」或「进入远程桌面」。",
            "异地连接时，被控电脑要保持开机并正在共享，两端都要能访问同一个公网中继。连接码用于找到共享，PIN 用于确认首次配对。");
        cards.Controls.Add(Row(Action(T("远程协助"), () => Navigate(hostPage)),
            Action(T("异地连接"), () => Navigate(networkPage), primary: true)));

        return Page(T("新手教程"), cards);
    }
}
