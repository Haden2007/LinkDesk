using System.ComponentModel;
using static LinkDesk.UiText;

namespace LinkDesk;

internal sealed partial class MainWindow
{
    private readonly List<Form> hiddenWithMain = [];
    private bool allowExit;
    private bool stopping;

    private void InitializeTray()
    {
        var menu = new ContextMenuStrip();
        void Add(string label, Action action) => menu.Items.Add(T(label), null, (_, _) => Guard(action));
        Add("打开主界面", RestoreFromTray);
        menu.Items.Add(new ToolStripSeparator());
        Add("输入连接码", () => OpenFromTray(() => ShowDirect()));
        Add("邀请连接", () => OpenFromTray(() => ShowDirect(incoming: true)));
        Add("设置", () => OpenFromTray(() => Navigate(settingsPage)));
        var share = new ToolStripMenuItem();
        menu.Items.Add(share);
        menu.Items.Add(new ToolStripSeparator());
        menu.Items.Add(T("彻底退出"), null, async (_, _) => await ExitFromTrayAsync());
        var icon = new NotifyIcon { Text = Text, Icon = Icon ?? SystemIcons.Application, ContextMenuStrip = menu, Visible = true };
        AgentSession? session = null;
        var clock = new System.Windows.Forms.Timer { Interval = 500 };
        void Revoke()
        {
            clock.Stop();
            session?.Dispose();
            session = null;
            icon.Text = Text;
        }
        clock.Tick += (_, _) =>
        {
            if (session == null || !session.Active || DesktopStreams.SingleDesktop()?.Id != session.ProcessId)
                Revoke();
        };
        menu.Opening += (_, _) =>
        {
            share.Enabled = session != null || DesktopStreams.SingleDesktop() != null;
            share.Text = session != null ? T("停止 AI 协作") : share.Enabled ?
                T("允许本机 AI 查看和操作远控窗口（10 分钟）") : T("AI 协作需要一个桌面鼠标模式的远控窗口");
        };
        share.Click += (_, _) =>
        {
            if (session != null) { Revoke(); return; }
            if (DesktopStreams.SingleDesktop() is not { } peer) return;
            session = new AgentSession(peer);
            icon.Text = T("LinkDesk · AI 协作中，右键可停止");
            clock.Start();
        };
        icon.MouseClick += (_, e) => { if (e.Button == MouseButtons.Left) RestoreFromTray(); };
        Disposed += (_, _) =>
        {
            Revoke();
            clock.Dispose();
            icon.Visible = false;
            icon.Dispose();
            menu.Dispose();
        };
    }

    protected override void OnFormClosing(FormClosingEventArgs e)
    {
        if (e.CloseReason == CloseReason.UserClosing && !allowExit && !ReopenForLanguage)
        {
            e.Cancel = true;
            if (Visible)
            {
                hiddenWithMain.Clear();
                foreach (var window in OwnedForms.Where(window => window.Visible && !window.Modal))
                {
                    hiddenWithMain.Add(window);
                    window.Hide();
                }
                Hide();
            }
        }
        base.OnFormClosing(e);
    }

    internal void RestoreFromTray()
    {
        if (IsDisposed || Disposing) return;
        if (WindowState == FormWindowState.Minimized)
        {
            const int wmSysCommand = 0x0112, scRestore = 0xF120;
            SendMessage(Handle, wmSysCommand, scRestore, 0);
        }
        if (!Visible) Show();
        foreach (var window in hiddenWithMain.Where(window => !window.IsDisposed)) window.Show();
        hiddenWithMain.Clear();
        (OwnedForms.LastOrDefault(window => window.Visible && window.Modal) ?? this).Activate();
    }

    private void OpenFromTray(Action action)
    {
        RestoreFromTray();
        if (Enabled) action();
    }

    internal void ExitForUpdate()
    {
        allowExit = true;
        Close();
    }

    private async Task ExitFromTrayAsync()
    {
        if (stopping) return;
        stopping = true;
        try
        {
            await RemoteConnections.StopIntegratedHostAsync();
            await DesktopStreams.StopAsync();
            ExitForUpdate();
        }
        catch (Exception e) when (e is Win32Exception or InvalidOperationException or System.ServiceProcess.TimeoutException or UnauthorizedAccessException)
        {
            RestoreFromTray();
            state.Text = F("未能彻底退出。{0}", e.Message);
        }
        finally { stopping = false; }
    }
}
