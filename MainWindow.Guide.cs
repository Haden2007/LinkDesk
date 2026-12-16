using static LinkDesk.UiText;

namespace LinkDesk;

internal sealed partial class MainWindow
{
    private Panel BuildTutorialPage()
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

        Section("邀请手机或平板",
            "打开「远程连接」，开启「允许被控」。点「邀请连接」，首次使用时生成连接码。",
            "在鸿蒙 LinkDesk 的「我的设备」点加号扫码。也可以把连接码粘贴到另一台设备。");
        Section("连接其他电脑",
            "在「远程连接」粘贴对方的连接码，按回车。配对后，从「全部设备」选择电脑即可再次连接。");
        Section("管理邀请",
            "只向可信设备提供连接码。关闭二维码后，连接码依然有效。要停止使用当前邀请，请在邀请窗口撤销。",
            "在邀请窗口展开「文件与剪贴板」，选择要共享的内容或允许接收。");
        cards.Controls.Add(Row(Action(T("远程连接"), () => Navigate(assistancePage), primary: true)));

        return Page(T("使用说明"), cards);
    }
}
