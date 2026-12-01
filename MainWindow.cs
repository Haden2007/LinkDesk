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
    private readonly CheckBox desktopMouse = new() { Text = T("桌面鼠标模式"), Checked = true, AutoSize = true, Margin = new Padding(8, 5, 0, 0) };
    private readonly Label selectedName = Heading("", 20);
    private readonly Label selectedAddress = Note("");
    private readonly Label deviceCount = Note("");
    private readonly Label localStatus = Note("");
    private readonly Label localAddress = Note(T("暂无可用网络地址"));
    private readonly Button wakeButton;
    private readonly Button connectButton;
    private readonly Button pairButton;
    private readonly Button checkButton;
    private readonly Button editButton;
    private readonly Button removeButton;
    private readonly Button startHostButton;
    private readonly Button stopHostButton;
    private readonly Label hostState = Note("");
    private readonly ListBox localAddresses = new() { Width = 580, Height = 112, IntegralHeight = false };
    private readonly RelayConnections relay;
    private LocalSettings settings = new();
    private bool storageAvailable = true;

    internal bool ReopenForLanguage { get; private set; }

    public MainWindow(RelayConnections relay, bool openSettings = false)
    {
        this.relay = relay;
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

        editButton = Action(T("编辑"), () => EditDevice(Selected));
        removeButton = Action(T("移除"), RemoveDevice);
        var addButton = Action(T("添加设备"), () => EditDevice());
        addButton.Enabled = storageAvailable;

        presetBox.Items.AddRange([
            new StreamPreset(T("标清 · 720p / 30 帧"), "1280x720", "30", "5000"),
            new StreamPreset(T("均衡 · 1080p / 60 帧"), "1920x1080", "60", "15000"),
            new StreamPreset(T("高清 · 1440p / 60 帧"), "2560x1440", "60", "24000"),
            new StreamPreset(T("超清 · 4K / 60 帧"), "3840x2160", "60", "40000")]);
        presetBox.SelectedIndex = 1;
        connectButton = Action(T("进入桌面"), OpenRemoteDesktop, primary: true);
        pairButton = Action(T("首次配对"), Pair);
        wakeButton = Action(T("唤醒"), async () => await Wake());
        checkButton = Action(T("检测连接"), async () => await CheckConnection());
        startHostButton = Action(T("启动被控服务"), async () => await ChangeHostState(true), primary: true);
        stopHostButton = Action(T("停止被控服务"), async () => await ChangeHostState(false));
        var hostPage = BuildAssistancePage();

        var mobilePage = Page(T("手机 / 平板"), SectionCard(290, Stack(
            Heading(T("手机连电脑"), 16),
            Note(T("Android 请安装 LinkDesk APK。手机用流量或另一处 Wi-Fi 时，点首页「输入连接码」。")),
            Row(Action(T("新手教程"), () => Navigate(guidePage), primary: true),
                Action(T("iPhone / iPad 下载"), () => Open(RemoteConnections.MoonlightApple))),
            Heading(T("使用实体键鼠")),
            Note(T("先通过蓝牙或 USB 在手机、平板的系统中连接键盘和鼠标。进入串流后，测试打字、左右键、滚轮和拖动。")),
            Note(T("办公时使用桌面指针。玩需要锁定鼠标的游戏时，使用相对鼠标模式（以客户端提供的设置为准）。系统保留快捷键和鼠标捕获能力随设备与系统版本而异。")))));

        var networkPage = Page(T("异地连接"), SectionCard(325, Stack(
            Heading(T("UDP 直连"), 16),
            Note(T("被控电脑与 Windows 或鸿蒙控制端交换一次性连接码，通过 IPv6 或 IPv4 UDP 直连。")),
            Row(Action(T("使用连接码"), ShowDirect, primary: true), Action(T("新手教程"), () => Navigate(guidePage))),
            Row(Action(T("LinkDesk 自建中继"), ShowRelay)),
            Heading(T("唤醒电脑")),
            Note(T("在设备设置中填写被控有线网卡的 MAC 地址，按需填写本地子网的广播地址。电脑需启用 Wake-on-LAN。此处的唤醒按钮用于同一局域网。")))));

        BuildWorkspace(addButton, hostPage, mobilePage, networkPage);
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
        localAddresses.SelectedIndexChanged += (_, _) =>
            localAddress.Text = localAddresses.SelectedItem is LocalAddress entry ? entry.Address.ToString() : T("暂无可用网络地址");
        RefreshLocalAddresses();
        RefreshHostStatus();
        state.Visible = !storageAvailable;
        state.TextChanged += (_, _) => state.Visible = state.Text.Length > 0;
        ResumeLayout(performLayout: true);
        Shown += (_, _) =>
        {
            var available = Screen.FromControl(this).WorkingArea;
            if (Width > available.Width || Height > available.Height)
                Bounds = new Rectangle(available.Location, new Size(Math.Min(Width, available.Width), Math.Min(Height, available.Height)));
            RefreshDevices();
            if (openSettings) Navigate(settingsPage);
        };
        DpiChanged += (_, _) => BeginInvoke(UpdateDeviceDirectory);
    }

    private RemoteDevice? Selected => devices.SelectedItem as RemoteDevice;

    private static Label Heading(string text, float size = 13) => new()
    {
        Text = text, AutoSize = true, Font = new Font("Microsoft YaHei UI", size, FontStyle.Bold), ForeColor = Ink,
        MaximumSize = new Size(680, 0), Margin = new Padding(0, 0, 0, 10)
    };

    private static Label Note(string text) => new()
    {
        Text = text, AutoSize = true, ForeColor = Muted, MaximumSize = new Size(640, 0), Margin = new Padding(0, 0, 0, 8)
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

    private static Button StyledButton(string text, bool primary = false)
    {
        using var measurementFont = new Font("Microsoft YaHei UI", 13f, FontStyle.Regular, GraphicsUnit.Pixel);
        var button = new RoundedButton(9)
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
        selectedAddress.Text = T("未检测");
        selectedAddress.BackColor = Tint;
        selectedAddress.ForeColor = Muted;
        quickAppButton.Text = selected?.App ?? "Desktop";
        editButton.Enabled = removeButton.Enabled = storageAvailable && selected is not null;
        connectButton.Enabled = pairButton.Enabled = checkButton.Enabled = selected is not null;
        wakeButton.Enabled = selected is not null && selected.Mac.Length > 0;
    }

    private void EditDevice(RemoteDevice? existing = null)
    {
        using var editor = new DeviceEditor(existing);
        if (editor.ShowDialog(this) != DialogResult.OK || editor.Device is not { } entry) return;
        var updated = settings.Devices.ToList();
        if (existing is null) updated.Add(entry);
        else updated[devices.SelectedIndex] = entry;
        var next = new LocalSettings { Devices = updated, MoonlightPath = settings.MoonlightPath };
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
        var next = new LocalSettings { Devices = settings.Devices.ToList(), MoonlightPath = settings.MoonlightPath };
        next.Devices.RemoveAt(devices.SelectedIndex);
        next.Save();
        settings = next;
        RefreshDevices();
        Navigate(directoryPage);
        state.Text = T("已从 LinkDesk 列表移除。可在 Sunshine 管理页撤销实际配对。");
    }

    private void Connect()
    {
        if (Selected is { } entry) Connect(entry);
    }

    private void OpenRemoteDesktop()
    {
        if (Selected is { } entry) Connect(entry with { App = "Desktop" });
    }

    private void Connect(RemoteDevice entry)
    {
        if (presetBox.SelectedItem is StreamPreset preset && Launch(RemoteConnections.StreamArguments(entry, preset, desktopMouse.Checked)))
            state.Text = F("正在连接 {0}。", entry.Name);
    }

    private void Pair()
    {
        if (Selected is { } entry) Pair(entry.Address);
    }

    private void Pair(string address)
    {
        if (Launch("pair", "--", address))
            state.Text = T("请在被控电脑通过 LinkDesk 的「配对验证」输入 PIN。");
    }

    private bool Launch(params string[] args)
    {
        var path = RemoteConnections.FindMoonlight(settings.MoonlightPath);
        if (path is null)
        {
            state.Text = T("缺少串流组件。请运行完整的 LinkDesk 安装包。");
            return false;
        }
        RemoteConnections.LaunchMoonlight(path, args);
        return true;
    }

    private void ChooseMoonlight()
    {
        using var picker = new OpenFileDialog { Filter = "Moonlight (Moonlight.exe)|Moonlight.exe", CheckFileExists = true };
        if (picker.ShowDialog(this) != DialogResult.OK) return;
        var next = new LocalSettings { Devices = settings.Devices, MoonlightPath = picker.FileName };
        if (storageAvailable) next.Save();
        settings = next;
        state.Text = T("已选择 Moonlight 程序。");
    }

    private async Task CheckConnection()
    {
        if (Selected is not { } entry) return;
        state.Text = F("正在检测 {0} 的 TCP 47989 端口…", entry.Name);
        var check = await RemoteConnections.CheckHostAsync(entry.Address);
        if (!IsDisposed && Selected == entry)
        {
            var reachable = check.Reachable;
            selectedAddress.Text = reachable ? T("端口可达") : T("连接不可达");
            selectedAddress.BackColor = reachable ? Color.FromArgb(227, 245, 232) : Tint;
            selectedAddress.ForeColor = reachable ? Color.FromArgb(27, 101, 62) : Accent;
            var portMessage = reachable ? F("TCP 47989 可达 · 握手 {0} ms", check.ElapsedMilliseconds) : T("TCP 47989 不可达");
            var next = reachable ? T("可继续配对或尝试串流") : T("请检查地址、被控服务和防火墙");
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

    private void RefreshHostStatus()
    {
        startHostButton.Enabled = stopHostButton.Enabled = false;
        try
        {
            var service = RemoteConnections.GetHostServiceStatus();
            UpdateAssistanceToggle(service);
            startHostButton.Enabled = service == ServiceControllerStatus.Stopped;
            stopHostButton.Enabled = service == ServiceControllerStatus.Running;
            localStatus.ForeColor = service == ServiceControllerStatus.Running ? Accent : Muted;
            localStatus.Text = service switch
            {
                ServiceControllerStatus.Running => T("被控服务运行中"),
                ServiceControllerStatus.Stopped => T("被控服务已停止"),
                null => T("被控服务未安装"),
                _ => T("被控服务正在切换")
            };
            hostState.Text = service switch
            {
                ServiceControllerStatus.Running => T("被控服务正在运行。完成首次设置并配对后即可被其他设备控制。"),
                ServiceControllerStatus.Stopped => T("被控服务已停止。启动后可接收连接。"),
                null => T("尚未找到被控服务。请运行 LinkDesk 双角色安装包。"),
                _ => T("被控服务正在切换状态。")
            };
        }
        catch (Exception error) when (error is Win32Exception or InvalidOperationException or UnauthorizedAccessException)
        {
            hostState.Text = T("无法读取被控服务状态。");
            localStatus.Text = hostState.Text;
            localStatus.ForeColor = Muted;
            UpdateAssistanceToggle(null);
        }
    }

    private async Task ChangeHostState(bool start)
    {
        if (!start && MessageBox.Show(this, T("停止被控服务会断开正在进行的连接。是否继续？"), Text,
                MessageBoxButtons.YesNo, MessageBoxIcon.Warning, MessageBoxDefaultButton.Button2) != DialogResult.Yes) return;

        startHostButton.Enabled = stopHostButton.Enabled = false;
        if (acceptAssistance is not null) acceptAssistance.Enabled = false;
        hostState.Text = start ? T("正在启动被控服务…") : T("正在停止被控服务…");
        try { await RemoteConnections.SetHostServiceRunningAsync(start); }
        catch (Exception error) when (error is Win32Exception or InvalidOperationException or System.ServiceProcess.TimeoutException)
        {
            state.Text = error.Message;
        }
        finally { if (!IsDisposed) RefreshHostStatus(); }
    }

    private void RefreshLocalAddresses()
    {
        var previous = localAddresses.SelectedItem as LocalAddress;
        var addresses = RemoteConnections.LocalAddresses();
        localAddresses.Items.Clear();
        localAddresses.Items.AddRange(addresses);
        if (addresses.Length > 0) localAddresses.SelectedIndex = Math.Max(0, Array.IndexOf(addresses, previous));
    }

    private void CopyLocalAddress()
    {
        if (localAddresses.SelectedItem is not LocalAddress entry) return;
        Clipboard.SetText(entry.Address.ToString());
        state.Text = T("本机地址已复制。");
    }

    private static void Open(string destination) => RemoteConnections.Open(destination);
}
