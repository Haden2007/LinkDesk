using System.ComponentModel;
using static LinkDesk.UiText;

namespace LinkDesk;

internal sealed partial class MainWindow
{
    private readonly List<Form> hiddenWithMain = [];
    private bool allowExit;
    private bool stopping;
    private Action? revokeAgentAccess;
    private bool startingRelayShare;
    private readonly SessionBoundary sessions = new();
    // A language change rebuilds this form in the same process. A deliberate
    // pause lasts until the user re-enables hosting or launches LinkDesk again.
    private static bool pausedByUser;
    private bool Exiting => stopping || allowExit || ReopenForLanguage || IsDisposed || Disposing;
    private bool ClosingAccess => Exiting || sessions.Stopping;

    // All transitions are owned by the UI thread. A service/relay start that
    // already left the UI thread must settle before the final stop operation.
    internal sealed class SessionBoundary
    {
        private readonly HashSet<Task> pending = [];
        public int Generation { get; private set; }
        public bool Stopping { get; private set; }
        public bool CanComplete(int captured) => !Stopping && captured == Generation;
        public bool CanRestore(bool saved, bool paused) => !Stopping && saved && !paused;

        public async Task TrackAsync(Task operation)
        {
            pending.Add(operation);
            try { await operation; }
            finally { pending.Remove(operation); }
        }

        public async Task<T> TrackAsync<T>(Task<T> operation)
        {
            await TrackAsync((Task)operation);
            return await operation;
        }

        public async Task StopAsync(bool exit, Action? revokeAgent, IEnumerable<VoiceController> calls,
            IDisposable? incoming, IDisposable? iroh, IDisposable? outgoing, Action stopSharing,
            Func<Task> stopService)
        {
            int generation = ++Generation;
            Stopping = true;
            Exception? firstError = null;
            void Release(Action? action)
            {
                try { action?.Invoke(); }
                catch (Exception error) when (error is InvalidOperationException or IOException or
                    UnauthorizedAccessException or System.Runtime.InteropServices.ExternalException)
                { firstError ??= error; }
            }
            try
            {
                // Revoke first, even if Windows later rejects a service stop.
                Release(revokeAgent);
                foreach (var voice in calls.Where(c => c.Busy).ToArray()) Release(voice.HangUp);
                // Close() can be intercepted as "receive in background". Dispose
                // tears down the helper without invoking "delete invitation".
                if (incoming != null) Release(incoming.Dispose);
                if (iroh != null) Release(iroh.Dispose);
                if (exit && outgoing != null) Release(outgoing.Dispose);
                Release(stopSharing);
                if (pending.Count != 0)
                {
                    // The original caller handles startup errors. A failed
                    // startup must not prevent a user-requested shutdown.
                    await Task.WhenAll(pending.ToArray()).ConfigureAwait(
                        ConfigureAwaitOptions.ContinueOnCapturedContext | ConfigureAwaitOptions.SuppressThrowing);
                    Release(stopSharing);
                }
                if (generation == Generation) await TrackAsync(stopService());
                if (firstError != null) throw new InvalidOperationException(firstError.Message, firstError);
            }
            finally { if (generation == Generation) Stopping = false; }
        }
    }

    private Task StopSessionAccessAsync(bool exit) => sessions.StopAsync(exit, revokeAgentAccess,
        voiceCalls, directReceiveDialog, irohInvitation, directDialog, relay.StopSharing,
        () => exit ? RemoteConnections.StopIntegratedHostAsync() : RemoteConnections.SetHostServiceRunningAsync(false));

    private bool HasIncomingControl(VoiceController? self = null) => ClosingAccess ||
        VoiceController.HasOtherHost(voiceCalls, self, irohInvitation is { IsDisposed: false } ||
            startingRelayShare || relay.ActiveCode != null);

    private void ReceivingControl()
    {
        revokeAgentAccess?.Invoke();
        foreach (var voice in voiceCalls.Where(c => c.Busy).ToArray()) voice.CheckTimeout();
    }

    private void InitializeTray()
    {
        var menu = new ContextMenuStrip();
        void Add(string label, Action action) => menu.Items.Add(T(label), null, (_, _) => Guard(action));
        Add("打开主界面", RestoreFromTray);
        menu.Items.Add(new ToolStripSeparator());
        Add("输入连接码", () => OpenFromTray(() => ShowDirect()));
        Add("邀请连接", () => OpenFromTray(() => ShowDirect(incoming: true)));
        var endVoice = menu.Items.Add(T("结束语音或取消授权"), null, (_, _) =>
        {
            foreach (var voice in voiceCalls.Where(x => x.Busy).ToArray()) voice.HangUp();
        });
        Add("设置", () => OpenFromTray(() => Navigate(settingsPage)));
        var observeAI = new ToolStripMenuItem();
        var controlAI = new ToolStripMenuItem(T("允许本机 AI 查看和操作远控窗口（10 分钟）"));
        var stopAI = new ToolStripMenuItem();
        menu.Items.Add(observeAI);
        menu.Items.Add(controlAI);
        menu.Items.Add(stopAI);
        menu.Items.Add(new ToolStripSeparator());
        menu.Items.Add(T("彻底退出"), null, async (_, _) => await ExitFromTrayAsync());
        var icon = new NotifyIcon { Text = Text, Icon = Icon ?? SystemIcons.Application, ContextMenuStrip = menu, Visible = true };
        AgentSession? session = null;
        System.Diagnostics.Process? offeredPeer = null;
        nint offeredWindow = 0;
        var clock = new System.Windows.Forms.Timer { Interval = 500 };
        void UpdateInvitationTray()
        {
            // A running AI session owns the tooltip until its grant ends.
            // Never put a private code, error detail or file path here.
            if (session != null) return;
            var tooltip = receiver.Notice is { } notice ? Text + " · " + notice : Text;
            if (tooltip.Length > 63) tooltip = "LinkDesk · " + receiver.Notice;
            if (tooltip.Length > 63) tooltip = receiver.Notice is { Length: <= 63 } shortText ? shortText : "LinkDesk";
            if (icon.Text != tooltip) icon.Text = tooltip;
        }
        updateInvitationTray = UpdateInvitationTray;
        void Revoke()
        {
            clock.Stop();
            offeredPeer = null;
            offeredWindow = 0;
            session?.Dispose();
            session = null;
            stopAI.Enabled = false;
            stopAI.Text = T("AI 授权已结束");
            UpdateInvitationTray();
        }
        revokeAgentAccess = Revoke;
        void UpdateAgentStatus()
        {
            if (session == null) return;
            if (HasIncomingControl() || !session.Active || !session.MatchesTarget(DesktopStreams.SingleDesktop()))
            {
                Revoke();
                return;
            }
            session.DiscardStaleFrame();
            int left = session.SecondsRemaining;
            var level = T(session.CanInput ? "可查看和操作" : "仅查看");
            var status = F("AI {0} · 剩余 {1:00}:{2:00}", level, left / 60, left % 60);
            stopAI.Text = F("停止协作 · {0}", status);
            string tooltip = F("LinkDesk · {0}，右键可停止", status);
            if (icon.Text != tooltip) icon.Text = tooltip;
        }
        clock.Tick += (_, _) => UpdateAgentStatus();
        menu.Opening += (_, _) =>
        {
            endVoice.Visible = voiceCalls.Any(x => x.Busy);
            UpdateAgentStatus();
            bool receiving = HasIncomingControl();
            offeredPeer = session == null && !receiving ? DesktopStreams.SingleDesktop() : null;
            offeredWindow = offeredPeer?.MainWindowHandle ?? 0;
            observeAI.Visible = session == null;
            observeAI.Enabled = offeredPeer != null;
            observeAI.Text = T(receiving ? "本机正在接受远程连接，AI 协作已停用。" :
                offeredPeer == null ? "AI 协作仅支持单个桌面鼠标控制窗口" : "允许本机 AI 仅查看远控窗口（10 分钟）");
            controlAI.Visible = controlAI.Enabled = offeredPeer != null;
            stopAI.Visible = stopAI.Enabled = session != null;
        };
        void Grant(AgentAccess access)
        {
            // Never grant to a different process/window which became eligible
            // between opening the menu and clicking the command.
            if (session != null || offeredWindow == 0 || HasIncomingControl() ||
                DesktopStreams.SingleDesktop() is not { } peer ||
                !ReferenceEquals(peer, offeredPeer) || peer.MainWindowHandle != offeredWindow) return;
            offeredPeer = null;
            offeredWindow = 0;
            session = new AgentSession(peer, access);
            clock.Start();
            UpdateAgentStatus();
        }
        observeAI.Click += (_, _) => Grant(AgentAccess.Observe);
        controlAI.Click += (_, _) => Grant(AgentAccess.Control);
        stopAI.Click += (_, _) => Revoke();
        icon.MouseClick += (_, e) => { if (e.Button == MouseButtons.Left) RestoreFromTray(); };
        Disposed += (_, _) =>
        {
            updateInvitationTray = null;
            revokeAgentAccess = null;
            Revoke();
            clock.Dispose();
            icon.Visible = false;
            icon.Dispose();
            menu.Dispose();
        };
    }

    internal static bool MinimizeToTray(CloseReason reason, bool exit, bool reopen) =>
        reason == CloseReason.UserClosing && !exit && !reopen;

    protected override void OnFormClosing(FormClosingEventArgs e)
    {
        if (MinimizeToTray(e.CloseReason, allowExit, ReopenForLanguage))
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

    // Both updating and rebuilding the form for a language change dispose
    // owned windows, including hidden tunnels and one-use voice grants.
    private bool SessionInUse() =>
        directClientInUse?.Invoke() == true || DesktopStreams.HasRunningClient() ||
        HasIncomingControl() || receiver.Phase == InvitationPhase.Connected ||
        voiceCalls.Any(call => call.Busy);

    // An installer waiting on the desktop process may have been launched
    // before a connection came in. Leave the desktop running in this case.
    // An explicit Quit in the tray still uses the full teardown path below.
    internal void RequestUpdateExit()
    {
        if (Exiting) return;
        if (SessionInUse())
        {
            state.Text = T("连接或语音仍在使用中。请先结束会话，再安装更新。");
            return;
        }
        ExitForUpdate();
    }

    private void ExitForUpdate()
    {
        allowExit = true;
        Close();
    }

    private async Task ExitFromTrayAsync()
    {
        if (Exiting) return;
        stopping = true;
        try
        {
            try { await StopSessionAccessAsync(exit: true); }
            finally { await DesktopStreams.StopAsync(); }
            if (!IsDisposed && !Disposing) ExitForUpdate();
        }
        catch (Exception e) when (e is Win32Exception or InvalidOperationException or System.ServiceProcess.TimeoutException or UnauthorizedAccessException)
        {
            if (IsDisposed || Disposing) return;
            RestoreFromTray();
            state.Text = F("未能彻底退出。{0}", e.Message);
        }
        finally { stopping = false; }
    }
}
