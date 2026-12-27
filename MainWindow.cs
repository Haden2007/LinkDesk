using static LinkDesk.UiText;

using System.ComponentModel;
using System.ServiceProcess;
using System.Text.Json;

namespace LinkDesk;

internal sealed partial class MainWindow : Form
{
    private readonly ListBox devices = new() { Dock = DockStyle.Fill, IntegralHeight = false, BorderStyle = BorderStyle.None };
    private readonly Label state = new() { Dock = DockStyle.Fill, TextAlign = ContentAlignment.MiddleLeft, AutoEllipsis = true, ForeColor = Muted };
    private readonly ComboBox presetBox = new() { DropDownStyle = ComboBoxStyle.DropDownList, Width = 205, FlatStyle = FlatStyle.Flat };
    private readonly CheckBox desktopMouse = new AssistanceSwitch() { Text = T("桌面鼠标模式"), Checked = true, Size = new Size(180, 30) };
    private readonly CheckBox playAudioOnHost = new AssistanceSwitch() { Text = T("同时在被控电脑播放声音"), Size = new Size(244, 30) };
    private readonly Label selectedName = Heading("", 20);
    private readonly Label selectedAddress = Note("");
    private readonly Label deviceCount = Note("");
    private readonly Label localStatus = Note("");
    private int hostCheckVersion;
    private bool? hostReady;
    private string? hostServiceNotice;
    private readonly InvitationRecovery receiver = new();
    private Action? updateInvitationTray;
    private bool changingHost;
    private readonly Button wakeButton;
    private readonly Button connectButton;
    private readonly Button watchButton;
    private readonly Button checkButton;
    private readonly RelayConnections relay;
    private LocalSettings settings = new();
    private bool storageAvailable = true;
    private readonly Dictionary<RemoteDevice, string> reachability = [];
    private readonly CancellationTokenSource presenceLifetime = new();
    private readonly System.Windows.Forms.Timer presenceTimer = new() { Interval = 10000 };
    private readonly System.Windows.Forms.Timer networkSettled = new() { Interval = 350 };
    private CancellationTokenSource? presenceRound;
    private bool initialLayoutReady;

    private bool repaintPending;

    // Repaint the native child windows after Windows has restored their bounds.
    // Compositing the entire HWND tree can leave holes behind owned windows.
    private void QueueWindowRepaint()
    {
        if (repaintPending || !IsHandleCreated || Disposing || IsDisposed || !Visible ||
            WindowState == FormWindowState.Minimized) return;
        repaintPending = true;
        BeginInvoke(() =>
        {
            repaintPending = false;
            if (!IsDisposed && !Disposing && Visible && WindowState != FormWindowState.Minimized)
                Refresh();
        });
    }

    internal bool ReopenForLanguage { get; private set; }

    public MainWindow(RelayConnections relay, bool openSettings = false)
    {
        this.relay = relay;
        DoubleBuffered = true;
        ResizeRedraw = true;
        SuspendLayout();
        Text = T("LinkDesk 远程");
        if (Environment.ProcessPath is { } executable) Icon = Icon.ExtractAssociatedIcon(executable);
        StartPosition = FormStartPosition.CenterScreen;
        ClientSize = new Size(1040, 680);
        MinimumSize = new Size(840, 492);
        AutoScaleDimensions = new SizeF(96, 96);
        AutoScaleMode = AutoScaleMode.Dpi;
        Font = new Font("Microsoft YaHei UI", 10f);
        ForeColor = Ink;
        BackColor = Canvas;

        try { settings = LocalSettings.Load(); }
        catch (Exception error) when (error is IOException or UnauthorizedAccessException or JsonException)
        {
            storageAvailable = false;
            state.Text = T("无法读取设备列表，原文件已保留。");
        }

        playAudioOnHost.Checked = settings.PlayAudioOnHost;
        playAudioOnHost.CheckedChanged += (_, _) =>
        {
            if (!storageAvailable) return;
            var next = settings with { PlayAudioOnHost = playAudioOnHost.Checked };
            try
            {
                next.Save();
                settings = next;
            }
            catch (Exception error) when (error is IOException or UnauthorizedAccessException)
            {
                MessageBox.Show(this, T("声音设置将在本次连接生效，但无法保存到下次启动。"), Text,
                    MessageBoxButtons.OK, MessageBoxIcon.Warning);
            }
        };
        connectButton = Action(T("进入桌面"), OpenRemoteDesktop, primary: true);
        watchButton = Action(T("仅观看"), () => { if (Selected is { } device) OpenDesktop(device, viewOnly: true); });
        wakeButton = Action(T("唤醒"), async () => await Wake());
        checkButton = Action(T("检测连接"), async () => await CheckConnection());
        BuildWorkspace();
        InitializeTray();
        devices.SelectedIndexChanged += (_, _) =>
        {
            UpdateSelection();
            if (!refreshingDevices && Selected is not null) Navigate(deviceDetails);
        };
        devices.MouseClick += (_, args) =>
        {
            if (args.Button == MouseButtons.Left && devices.IndexFromPoint(args.Location) >= 0 && Selected is not null)
                Navigate(deviceDetails);
        };
        devices.DoubleClick += (_, _) => Guard(OpenRemoteDesktop);
        devices.KeyDown += (_, args) => { if (args.KeyCode == Keys.Enter) Guard(OpenRemoteDesktop); };
        RefreshHostStatus();
        state.Visible = !storageAvailable;
        state.TextChanged += (_, _) => state.Visible = state.Text.Length > 0;
        ResumeLayout(performLayout: true);
        if (openSettings) Navigate(settingsPage);
        Shown += (_, _) =>
        {
            // Finish painting the first frame before opening the receiver and
            // starting processes which can otherwise block child WM_PAINT.
            Refresh();
            BeginInvoke(() =>
            {
                if (IsDisposed || Disposing) return;
                presenceTimer.Start();
                RefreshHostStatus();
                RestoreSavedDirectReceiver();
                _ = RefreshDeviceStatusAsync();
            });
        };
        var lastState = WindowState;
        Resize += (_, _) =>
        {
            if (lastState == WindowState) return;
            lastState = WindowState;
            QueueWindowRepaint();
        };
        VisibleChanged += (_, _) =>
        {
            QueueWindowRepaint();
            if (Visible && presenceTimer.Enabled) RefreshHostStatus();
        };
        ResizeEnd += (_, _) => QueueWindowRepaint();
        DpiChanged += (_, _) =>
        {
            if (initialLayoutReady) BeginInvoke(UpdateDeviceDirectory);
            QueueWindowRepaint();
        };
        presenceTimer.Tick += (_, _) =>
        {
            if (Visible && WindowState != FormWindowState.Minimized) RefreshHostStatus();
            _ = RefreshDeviceStatusAsync();
        };
        networkSettled.Tick += (_, _) =>
        {
            networkSettled.Stop();
            _ = RefreshDeviceStatusAsync(restart: true);
        };
        System.Net.NetworkInformation.NetworkChange.NetworkAddressChanged += NetworkChanged;
        void ReleasePresence(object? sender, EventArgs args)
        {
            Disposed -= ReleasePresence;
            System.Net.NetworkInformation.NetworkChange.NetworkAddressChanged -= NetworkChanged;
            networkSettled.Dispose();
            presenceTimer.Dispose();
            presenceLifetime.Cancel();
            presenceLifetime.Dispose();
        }
        Disposed += ReleasePresence;
    }

    private void NetworkChanged(object? sender, EventArgs args)
    {
        if (!IsHandleCreated || IsDisposed || Disposing) return;
        try
        {
            BeginInvoke(() =>
            {
                if (IsDisposed || Disposing) return;
                networkSettled.Stop();
                networkSettled.Start();
            });
        }
        catch (InvalidOperationException) when (!IsHandleCreated || IsDisposed || Disposing) { }
    }

    protected override void SetVisibleCore(bool value)
    {
        if (value && !initialLayoutReady)
        {
            // Creating the hidden handle resolves the startup monitor and its DPI.
            var area = Screen.FromHandle(Handle).WorkingArea;
            if (MinimumSize.Width > area.Width || MinimumSize.Height > area.Height)
                MinimumSize = new Size(Math.Min(MinimumSize.Width, area.Width), Math.Min(MinimumSize.Height, area.Height));
            if (!area.Contains(Bounds))
            {
                var size = new Size(Math.Min(Width, area.Width), Math.Min(Height, area.Height));
                Bounds = new Rectangle(area.Left + (area.Width - size.Width) / 2,
                    area.Top + (area.Height - size.Height) / 2, size.Width, size.Height);
            }
            RefreshDevices();
            initialLayoutReady = true;
        }
        base.SetVisibleCore(value);
    }

    private RemoteDevice? Selected => devices.SelectedItem as RemoteDevice;

    private static Label Heading(string text, float size = 13) => new()
    {
        Text = text, UseMnemonic = false, AutoSize = true, Font = new Font("Microsoft YaHei UI", size, FontStyle.Bold), ForeColor = Ink,
        MaximumSize = new Size(680, 0), Margin = new Padding(0, 0, 0, 10)
    };

    private static Label Note(string text) => new()
    {
        Text = text, UseMnemonic = false, AutoSize = true, ForeColor = Muted, MaximumSize = new Size(640, 0), Margin = new Padding(0, 0, 0, 8)
    };

    private static FlowLayoutPanel Stack(params Control[] controls)
    {
        var panel = new FlowLayoutPanel
        {
            Dock = DockStyle.Fill, FlowDirection = FlowDirection.TopDown, WrapContents = false,
            AutoScroll = true, Padding = new Padding(20, 20, 12, 8), BackColor = Color.White
        };
        panel.Controls.AddRange(controls);
        return panel;
    }

    private static FlowLayoutPanel Row(params Control[] controls)
    {
        var panel = new FlowLayoutPanel { AutoSize = true, AutoSizeMode = AutoSizeMode.GrowAndShrink, WrapContents = false, Margin = new Padding(0, 0, 0, 8) };
        panel.Controls.AddRange(controls);
        return panel;
    }

    private Button Action(string text, Action callback, bool primary = false)
    {
        var button = StyledButton(text, primary);
        button.Click += (_, _) => Guard(callback);
        return button;
    }

    internal static Button StyledButton(string text, bool primary = false)
    {
        using var measurementFont = new Font("Microsoft YaHei UI", 13f, FontStyle.Regular, GraphicsUnit.Pixel);
        var button = new RoundedButton(16)
        {
            Text = text, Size = new Size(Math.Max(76, TextRenderer.MeasureText(text, measurementFont).Width + 27), 31),
            FlatStyle = FlatStyle.Flat, Margin = new Padding(0, 0, 8, 0), BackColor = primary ? Accent : Color.White,
            ForeColor = primary ? Color.White : Ink, UseVisualStyleBackColor = false,
        };
        button.FlatAppearance.BorderColor = primary ? Accent : Stroke;
        button.FlatAppearance.MouseOverBackColor = primary ? Color.FromArgb(167, 56, 15) : Tint;
        return button;
    }

    private void Guard(Action callback)
    {
        try { callback(); }
        catch (Exception error) when (error is IOException or UnauthorizedAccessException or Win32Exception or InvalidOperationException or System.Runtime.InteropServices.ExternalException)
        {
            state.Text = error.Message;
        }
    }

    private void RefreshDevices(RemoteDevice? focus = null)
    {
        refreshingDevices = true;
        try
        {
            devices.Items.Clear();
            devices.Items.AddRange(settings.Devices.ToArray());
            devices.SelectedIndex = focus is null ? -1 : devices.Items.IndexOf(focus);
        }
        finally { refreshingDevices = false; }
        UpdateDeviceDirectory();
        UpdateSelection();
    }

    private void UpdateSelection()
    {
        var selected = Selected;
        selectedName.Text = selected?.Name ?? T("尚未选择电脑");
        selectedAddress.Text = selected is null ? T("未检测") : DeviceStatus(selected);
        selectedAddress.BackColor = Tint;
        selectedAddress.ForeColor = Muted;
        connectButton.Enabled = watchButton.Enabled = checkButton.Enabled = selected is not null;
        wakeButton.Enabled = selected is not null && selected.Mac.Length > 0;
    }

    private void EditDevice(RemoteDevice? existing = null)
    {
        if (existing?.DirectId is not null) return;
        using var editor = new DeviceEditor(existing);
        if (editor.ShowDialog(this) != DialogResult.OK || editor.Device is not { } entry) return;
        var updated = settings.Devices.ToList();
        if (existing is null) updated.Add(entry);
        else updated[devices.SelectedIndex] = entry;
        var next = settings with { Devices = updated };
        next.Save();
        settings = next;
        RefreshDevices(entry);
        Navigate(deviceDetails);
        state.Text = T("设备已保存。");
    }

    private void RemoveDevice()
    {
        if (Selected is not { } entry || MessageBox.Show(this, F("从设备列表移除「{0}」？", entry.Name), Text, MessageBoxButtons.YesNo,
                MessageBoxIcon.Question, MessageBoxDefaultButton.Button2) != DialogResult.Yes) return;
        var next = settings with { Devices = settings.Devices.ToList() };
        next.Devices.RemoveAt(devices.SelectedIndex);
        next.Save();
        settings = next;
        RefreshDevices();
        Navigate(directoryPage);
        state.Text = T("已从设备列表移除。原有授权仍有效。");
    }

    private void OpenRemoteDesktop()
    {
        if (Selected is { } device) OpenDesktop(device, viewOnly: false);
    }

    private void OpenDesktop(RemoteDevice device, bool viewOnly)
    {
        if (device.DirectId.HasValue) ShowDirect(saved: device, watchOnly: viewOnly);
        else Connect(device with { App = "Desktop" }, viewOnly);
    }

    private void RememberDirectDevice(Guid id, string name, string code)
    {
        var existing = settings.Devices.Find(device => device.DirectId == id);
        if (existing is not null && existing.Name == name)
        {
            try { if (DirectConnection.ReadInvitation(existing) == code) return; }
            catch (InvalidOperationException) { /* Replace an unreadable invitation with the current one. */ }
        }
        var entry = new RemoteDevice(name, id.ToString("D"), "Desktop", "", "255.255.255.255")
        {
            DirectId = id, Invitation = DirectConnection.ProtectInvitation(code)
        };
        var updated = settings.Devices.Where(device => device.DirectId != id).Append(entry).ToList();
        var next = settings with { Devices = updated };
        next.Save();
        settings = next;
        RefreshDevices(entry);
    }

    private string DeviceStatus(RemoteDevice entry) =>
        entry.DirectId is Guid id && id == activeDirectId ? T("已直连") :
        reachability.GetValueOrDefault(entry, T("正在查找"));

    private async Task RefreshDeviceStatusAsync(bool restart = false)
    {
        if (IsDisposed || Disposing || (presenceRound != null && !restart)) return;
        presenceRound?.Cancel();
        using var round = CancellationTokenSource.CreateLinkedTokenSource(presenceLifetime.Token);
        presenceRound = round;
        var token = round.Token;
        try
        {
            var entries = settings.Devices.ToArray();
            foreach (var removed in reachability.Keys.Except(entries).ToArray()) reachability.Remove(removed);
            using var slots = new SemaphoreSlim(4);
            await Task.WhenAll(entries.OrderByDescending(entry => entry == Selected)
                .Select(device => RefreshOneAsync(device, slots, token)));
        }
        catch (OperationCanceledException) when (token.IsCancellationRequested) { }
        finally { if (presenceRound == round) presenceRound = null; }
    }

    private async Task RefreshOneAsync(RemoteDevice device, SemaphoreSlim slots, CancellationToken token)
    {
        await slots.WaitAsync(token);
        string status;
        try
        {
            if (device.DirectId is Guid id)
            {
                status = id == activeDirectId ? T("正在查找") :
                    F("{0} 邀请可达", await DirectConnection.CheckInvitationAsync(device, token));
            }
            else
            {
                var check = await RemoteConnections.CheckHostAsync(device.Address);
                status = check.Reachable ? T("端口可达") : T("连接不可达");
            }
        }
        catch (Exception e) when (e is InvalidOperationException or IOException or Win32Exception or
            JsonException or UnauthorizedAccessException)
        {
            status = T("邀请暂不可用");
        }
        finally { slots.Release(); }
        if (IsDisposed || token.IsCancellationRequested || !settings.Devices.Contains(device)) return;
        reachability[device] = status;
        if (directoryStatus.TryGetValue(device, out var label)) label.Text = DeviceStatus(device);
        if (Selected == device) selectedAddress.Text = DeviceStatus(device);
    }

    private void Connect(RemoteDevice entry, bool viewOnly)
    {
        if (presetBox.SelectedItem is StreamPreset preset &&
            Launch(RemoteConnections.StreamArguments(entry, preset, desktopMouse.Checked, playAudioOnHost.Checked, settings.AdaptiveRate, viewOnly)))
            state.Text = F(viewOnly ? "正在以仅观看模式连接 {0}。" : "正在连接 {0}。", entry.Name);
    }

    private bool Launch(params string[] args)
    {
        if (Exiting) return false;
        var path = RemoteConnections.FindStreamer();
        if (path is null)
        {
            state.Text = T("缺少串流组件。请运行完整的 LinkDesk 安装包。");
            return false;
        }
        revokeAgentAccess?.Invoke();
        RemoteConnections.LaunchStreamer(path, args);
        return true;
    }

    private async Task CheckConnection()
    {
        if (Selected is not { } entry) return;
        if (entry.DirectId is not null)
        {
            await RefreshDeviceStatusAsync();
            return;
        }
        state.Text = F("正在检测 {0} 的 TCP 47989 端口…", entry.Name);
        var check = await RemoteConnections.CheckHostAsync(entry.Address);
        if (!IsDisposed && Selected == entry)
        {
            var reachable = check.Reachable;
            selectedAddress.Text = reachable ? T("端口可达") : T("连接不可达");
            selectedAddress.BackColor = reachable ? Color.FromArgb(227, 245, 232) : Tint;
            selectedAddress.ForeColor = reachable ? Color.FromArgb(27, 101, 62) : Accent;
            var portMessage = reachable ? F("TCP 47989 可达 · 握手 {0} ms", check.ElapsedMilliseconds) : T("TCP 47989 不可达");
            var next = reachable ? T("可以尝试连接") : T("请检查地址、被控服务和防火墙");
            state.Text = F("{0}。{1}。", portMessage, next);
        }
    }

    private async Task Wake()
    {
        if (Selected is not { } entry) return;
        try
        {
            await RemoteConnections.WakeAsync(entry);
            state.Text = F("已发送唤醒包给 {0}。开机后可检测连接。", entry.Name);
        }
        catch (Exception error) when (error is ArgumentException or FormatException or System.Net.Sockets.SocketException)
        {
            state.Text = F("唤醒发送失败。{0}", error.Message);
        }
    }

    private void RenderHostStatus()
    {
        if (IsDisposed || Disposing) return;
        updateInvitationTray?.Invoke();
        if (changingHost) return;
        var status = receiver.Describe(hostServiceNotice, hostReady);
        localStatus.ForeColor = status.Ready ? Accent : Muted;
        if (localStatus.Text != status.Text) localStatus.Text = status.Text;
    }

    private void RefreshHostStatus()
    {
        if (changingHost || IsDisposed || Disposing) return;
        int version = ++hostCheckVersion;
        try
        {
            var service = RemoteConnections.GetHostServiceStatus();
            UpdateAssistanceToggle(service);
            if (service == ServiceControllerStatus.Running)
            {
                hostServiceNotice = null;
                RenderHostStatus();
                if (IsHandleCreated && Visible) _ = CheckHostReadinessAsync(version);
                return;
            }
            hostReady = null;
            hostServiceNotice = service switch
            {
                ServiceControllerStatus.Stopped => T("已暂停接收连接"),
                null => T("被控服务未安装"),
                _ => T("被控服务正在切换")
            };
        }
        catch (Exception error) when (error is Win32Exception or InvalidOperationException or UnauthorizedAccessException or System.Security.SecurityException)
        {
            hostReady = null;
            hostServiceNotice = T("无法读取被控服务状态。");
            UpdateAssistanceToggle(null);
        }
        RenderHostStatus();
    }

    private async Task CheckHostReadinessAsync(int version)
    {
        var token = presenceLifetime.Token;
        try
        {
            // The service wrapper starts before the encoder and RTSP sockets.
            // Keep the last result on screen during a background refresh.
            for (int attempt = 0; attempt < 5; attempt++)
            {
                if (attempt > 0) await Task.Delay(1000, token);
                if (token.IsCancellationRequested || version != hostCheckVersion || !Visible) return;
                var ready = await Task.Run(HostRoute.IsReady, token);
                if (token.IsCancellationRequested || version != hostCheckVersion || !Visible) return;
                if (ready || attempt == 4 || hostReady == true)
                {
                    hostReady = ready;
                    RenderHostStatus();
                }
                if (ready) return;
            }
        }
        catch (OperationCanceledException) when (token.IsCancellationRequested) { }
    }

    private async Task ChangeHostState(bool start)
    {
        if (changingHost || ClosingAccess) return;
        if (!start && MessageBox.Show(this, T("停止被控将断开接收中的连接、结束语音并撤销 AI 授权。已配对设备会保留。是否继续？"), Text,
                MessageBoxButtons.YesNo, MessageBoxIcon.Warning, MessageBoxDefaultButton.Button2) != DialogResult.Yes) return;
        if (ClosingAccess) return;

        changingHost = true;
        hostCheckVersion++;
        hostReady = null;
        if (acceptAssistance is not null) acceptAssistance.Enabled = false;
        localStatus.Text = start ? T("正在启动被控服务…") : T("正在停止被控服务…");
        try
        {
            if (!start)
            {
                pausedByUser = true;
                receiver.Stop();
                await StopSessionAccessAsync(exit: false);
                return;
            }
            int generation = sessions.Generation;
            await sessions.TrackAsync(RemoteConnections.SetHostServiceRunningAsync(true));
            if (Exiting || !sessions.CanComplete(generation)) return;
            pausedByUser = false;
            RestoreSavedDirectReceiver();
        }
        catch (Exception error) when (error is Win32Exception or InvalidOperationException or
            UnauthorizedAccessException or System.ServiceProcess.TimeoutException)
        {
            if (!Exiting) state.Text = error.Message;
        }
        finally
        {
            changingHost = false;
            if (!IsDisposed) RefreshHostStatus();
        }
    }
}
