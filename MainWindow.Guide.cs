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

        var check = StyledButton(T("检查本机"));
        var result = Note(T("检查本机的串流组件和被控服务，无需管理员权限。"));
        result.AccessibleName = T("本机检查结果");
        check.Click += async (_, _) =>
        {
            if (!check.Enabled) return;
            check.Enabled = false;
            result.Text = T("正在检查本机…");
            try
            {
                var details = await Task.Run(LocalDiagnostics.Inspect);
                if (!cards.IsDisposed) result.Text = details;
            }
            catch (Exception ex) when (ex is IOException or InvalidOperationException or
                UnauthorizedAccessException or System.ComponentModel.Win32Exception or System.Security.SecurityException)
            {
                if (!cards.IsDisposed) result.Text = T("本机检查未能完成，请稍后重试。");
            }
            finally
            {
                if (!cards.IsDisposed) check.Enabled = true;
            }
        };
        cards.Controls.Add(Heading("LinkDesk  " + Application.ProductVersion.Split('+')[0], 14));
        cards.Controls.Add(result);
        cards.Controls.Add(Row(check, Action(T("远程连接"), () => Navigate(assistancePage), primary: true)));
        cards.Controls.Add(Spacer(12));
        Section("邀请手机或平板",
            "打开「远程连接」，开启「允许被控」。点「邀请连接」，首次使用时生成连接码。",
            "在鸿蒙 LinkDesk 的「我的设备」点加号扫码。也可以把连接码粘贴到另一台设备。");
        Section("连接其他电脑",
            "在「远程连接」粘贴对方的连接码，按回车。配对后，从「全部设备」选择电脑即可再次连接。");
        Section("仅语音",
            "已配对的电脑可以点「仅语音」发起通话。通话中点「通话设备」可更换麦克风和扬声器。",
            "本次通话不传输桌面，也不能操作键鼠或传文件。原连接码仍可用于以后的远控，请只分享给可信设备。");
        Section("管理邀请",
            "只向可信设备提供连接码。关闭二维码后，连接码依然有效。要停止使用当前邀请，请在邀请窗口撤销。",
            "在邀请窗口展开「文件与剪贴板」，选择要共享的内容或允许接收。");
        Section("语音与麦克风",
            "已配对设备重连后默认免确认。可在「邀请连接」的「语音与麦克风」中关闭。新设备或旧版客户端可在连接前申请一次授权，5 分钟有效。",
            "连接后，在控制端选择同一模式。远程麦克风需要被控电脑已有可用的虚拟音频设备。",
            "仅观看时也能发起已授权的语音通话，不能操作键鼠或使用远程麦克风。",
            "通话中点浮窗里的「通话设备」，选好麦克风和扬声器后点「立即切换」。只对本次通话生效。");

        return Page(T("使用说明"), cards);
    }
}
