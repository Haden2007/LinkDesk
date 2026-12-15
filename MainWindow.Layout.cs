using static LinkDesk.UiText;

using System.Drawing.Drawing2D;
using System.Runtime.InteropServices;
using System.ServiceProcess;

namespace LinkDesk;

internal sealed partial class MainWindow
{
    private static readonly Color Ink = Color.FromArgb(36, 29, 25);
    private static readonly Color Muted = Color.FromArgb(116, 98, 88);
    private static readonly Color Accent = Color.FromArgb(188, 66, 19);
    private static readonly Color Canvas = Color.FromArgb(253, 248, 244);
    private static readonly Color Stroke = Color.FromArgb(234, 220, 211);
    private static readonly Color Tint = Color.FromArgb(252, 237, 227);
    private static readonly Color Rail = Color.FromArgb(247, 238, 231);
    private static readonly Color RailSelected = Color.FromArgb(240, 222, 211);

    private readonly Panel pageSlot = new() { Dock = DockStyle.Fill, Margin = Padding.Empty, BackColor = Canvas };
    private readonly Dictionary<Panel, Button> navigation = [];
    private readonly Dictionary<RemoteDevice, Label> directoryStatus = [];
    private readonly Label settingsLabel = Heading(T("连接设置"), 18);
    private readonly Panel directoryRows = new()
    {
        Dock = DockStyle.Top, Height = 0, Margin = Padding.Empty
    };
    private Panel directoryPage = null!;
    private Panel deviceDetails = null!;
    private Panel assistancePage = null!;
    private Panel settingsPage = null!;
    private Panel? currentPage;
    private Panel? previousPage;
    private CheckBox? acceptAssistance;
    private bool refreshingDevices;
    private bool updatingAssistance;

    private Panel guidePage = null!;

    private void BuildWorkspace(Button addDevice, Panel hostPage, Panel mobilePage, Panel networkPage)
    {
        assistancePage = hostPage;
        directoryPage = BuildDirectoryPage(addDevice, mobilePage);
        deviceDetails = BuildDeviceDetails();
        settingsPage = BuildSettingsPage();
        guidePage = BuildTutorialPage(hostPage, networkPage);

        FormBorderStyle = FormBorderStyle.None;
        var frame = Grid(2, 2);
        frame.BackColor = Stroke;
        frame.Padding = new Padding(1);
        frame.ColumnStyles.Add(new ColumnStyle(SizeType.Absolute, 232));
        frame.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 100));
        frame.RowStyles.Add(new RowStyle(SizeType.Absolute, 46));
        frame.RowStyles.Add(new RowStyle(SizeType.Percent, 100));
        var caption = BuildCaption();
        frame.Controls.Add(caption, 0, 0);
        frame.SetColumnSpan(caption, 2);

        var sidebar = Grid(1, 9);
        sidebar.BackColor = Rail;
        sidebar.Padding = new Padding(4, 6, 4, 0);
        sidebar.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 100));
        sidebar.RowStyles.Add(new RowStyle(SizeType.Absolute, 37));
        sidebar.RowStyles.Add(new RowStyle(SizeType.AutoSize));
        for (var i = 0; i < 5; i++) sidebar.RowStyles.Add(new RowStyle(SizeType.Absolute, 39));
        sidebar.RowStyles.Add(new RowStyle(SizeType.Percent, 100));
        sidebar.RowStyles.Add(new RowStyle(SizeType.Absolute, 51));
        var section = new Label { Dock = DockStyle.Fill, Text = T("▱  我的设备"), TextAlign = ContentAlignment.MiddleLeft, Padding = new Padding(13, 0, 0, 0) };
        sidebar.Controls.Add(section, 0, 0);

        devices.DrawMode = DrawMode.OwnerDrawFixed;
        devices.ItemHeight = 34;
        devices.BackColor = Rail;
        devices.DrawItem += DrawDevice;
        devices.AccessibleName = T("已保存的设备");
        devices.Dock = DockStyle.Top;
        devices.Margin = Padding.Empty;
        sidebar.Controls.Add(devices, 0, 1);
        AddNavigation(sidebar, 2, directoryPage, T("全部设备"), "\uE80A", indent: true);
        AddNavigation(sidebar, 3, networkPage, T("异地连接"), "\uE753");
        AddNavigation(sidebar, 4, assistancePage, T("远程协助"), "\uE8A7");
        AddNavigation(sidebar, 5, mobilePage, T("手机 / 平板"), "\uE8EA");
        AddNavigation(sidebar, 6, guidePage, T("新手教程"), "\uE897");
        AddNavigation(sidebar, 8, settingsPage, T("设置"), "\uE713");
        pageSlot.Controls.Add(deviceDetails);
        frame.Controls.Add(sidebar, 0, 1);

        var content = Grid(1, 2);
        content.BackColor = Canvas;
        content.RowStyles.Add(new RowStyle(SizeType.Percent, 100));
        content.RowStyles.Add(new RowStyle(SizeType.AutoSize));
        content.Controls.Add(pageSlot, 0, 0);
        state.Dock = DockStyle.Top;
        state.Height = 32;
        state.Margin = Padding.Empty;
        state.Padding = new Padding(20, 0, 10, 0);
        state.BackColor = Tint;
        content.Controls.Add(state, 0, 1);
        frame.Controls.Add(content, 1, 1);
        Controls.Add(frame);
        Navigate(directoryPage);
    }

    private Panel BuildCaption()
    {
        var caption = Grid(9, 1);
        caption.BackColor = Rail;
        caption.ColumnStyles.Add(new ColumnStyle(SizeType.Absolute, 40));
        caption.ColumnStyles.Add(new ColumnStyle(SizeType.Absolute, 28));
        caption.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 100));
        for (var i = 0; i < 6; i++) caption.ColumnStyles.Add(new ColumnStyle(SizeType.Absolute, i == 2 ? 12 : 44));
        var appIcon = new PictureBox { Dock = DockStyle.Fill, Margin = new Padding(2, 9, 2, 9), SizeMode = PictureBoxSizeMode.Zoom };
        if (Icon is { } icon) appIcon.Image = icon.ToBitmap();
        appIcon.Disposed += (_, _) => appIcon.Image?.Dispose();
        var name = new Label { Text = T("LinkDesk 远程"), TextAlign = ContentAlignment.MiddleLeft, Dock = DockStyle.Fill, Margin = Padding.Empty };
        caption.Controls.Add(CaptionAction("\uE72B", T("返回"), () => Navigate(previousPage ?? directoryPage)), 0, 0);
        caption.Controls.Add(appIcon, 1, 0);
        caption.Controls.Add(name, 2, 0);
        caption.Controls.Add(CaptionAction("\uE72C", T("刷新"), () => { RefreshLocalAddresses(); RefreshHostStatus(); _ = RefreshDeviceStatusAsync(restart: true); }), 3, 0);
        caption.Controls.Add(CaptionAction("\uE700", T("设置"), () => Navigate(settingsPage)), 4, 0);
        caption.Controls.Add(CaptionAction("\uE921", T("最小化"), () => WindowState = FormWindowState.Minimized), 6, 0);
        caption.Controls.Add(CaptionAction("\uE922", T("最大化或还原"), ToggleMaximize), 7, 0);
        caption.Controls.Add(CaptionAction("\uE8BB", T("关闭"), Close), 8, 0);
        foreach (var dragSurface in new Control[] { caption, appIcon, name })
        {
            dragSurface.MouseDown += (_, args) =>
            {
                if (args.Button != MouseButtons.Left) return;
                if (args.Clicks == 2) { ToggleMaximize(); return; }
                ReleaseCapture();
                SendMessage(Handle, 0xA1, 2, 0);
            };
        }
        return caption;
    }

    private void ToggleMaximize()
    {
        if (WindowState == FormWindowState.Maximized) WindowState = FormWindowState.Normal;
        else
        {
            MaximizedBounds = Screen.FromControl(this).WorkingArea;
            WindowState = FormWindowState.Maximized;
        }
    }

    private Button CaptionAction(string icon, string name, Action callback)
    {
        var button = new Button
        {
            Text = icon, Font = new Font("Segoe MDL2 Assets", 11f), AccessibleName = name, Dock = DockStyle.Fill,
            Margin = Padding.Empty, FlatStyle = FlatStyle.Flat, BackColor = Rail, ForeColor = Ink, UseVisualStyleBackColor = false
        };
        button.FlatAppearance.BorderSize = 0;
        button.FlatAppearance.MouseOverBackColor = RailSelected;
        button.Click += (_, _) => Guard(callback);
        return button;
    }

    protected override void WndProc(ref Message m)
    {
        const int NonClientHitTest = 0x84;
        base.WndProc(ref m);
        if (m.Msg != NonClientHitTest || m.Result != 1 || WindowState != FormWindowState.Normal) return;

        var packed = m.LParam.ToInt64();
        var point = PointToClient(new Point(unchecked((short)packed), unchecked((short)(packed >> 16))));
        var edge = Math.Max(5, DeviceDpi / 16);
        var column = point.X < edge ? -1 : point.X >= ClientSize.Width - edge ? 1 : 0;
        var row = point.Y < edge ? -1 : point.Y >= ClientSize.Height - edge ? 1 : 0;
        m.Result = (row, column) switch
        {
            (-1, -1) => 13, (-1, 0) => 12, (-1, 1) => 14,
            (0, -1) => 10, (0, 1) => 11,
            (1, -1) => 16, (1, 0) => 15, (1, 1) => 17,
            _ => 1
        };
    }

    [DllImport("user32.dll")]
    private static extern bool ReleaseCapture();

    [DllImport("user32.dll", EntryPoint = "SendMessageW")]
    private static extern nint SendMessage(nint handle, int message, nint wParam, nint lParam);

    private void AddNavigation(TableLayoutPanel sidebar, int row, Panel page, string text, string glyph, bool indent = false)
    {
        var button = new RoundedButton(7)
        {
            Text = text, AccessibleName = text, Dock = DockStyle.Fill, Margin = new Padding(0, 0, 0, 3),
            FlatStyle = FlatStyle.Flat, UseVisualStyleBackColor = false, ForeColor = Rail, BackColor = Rail
        };
        button.FlatAppearance.BorderSize = 0;
        button.FlatAppearance.MouseOverBackColor = RailSelected;
        button.Paint += (_, args) =>
        {
            var active = page == currentPage;
            var unit = DeviceDpi / 96f;
            var iconX = (int)((indent ? 30 : 13) * unit);
            if (active)
            {
                using var fill = new SolidBrush(RailSelected);
                using var strip = new SolidBrush(Accent);
                args.Graphics.FillRectangle(fill, button.ClientRectangle);
                args.Graphics.FillRectangle(strip, 0, button.Height / 4, Math.Max(2, (int)(3 * unit)), button.Height / 2);
            }
            using var icon = new Font("Segoe MDL2 Assets", 11f);
            var flags = TextFormatFlags.VerticalCenter | TextFormatFlags.Left | TextFormatFlags.NoPrefix;
            TextRenderer.DrawText(args.Graphics, glyph, icon, new Rectangle(iconX, 0, (int)(22 * unit), button.Height), active || indent ? Accent : Ink, flags);
            var textX = iconX + (int)(26 * unit);
            TextRenderer.DrawText(args.Graphics, text, Font, new Rectangle(textX, 0, button.Width - textX, button.Height), Ink, flags);
            if (button.Focused && ShowFocusCues) ControlPaint.DrawFocusRectangle(args.Graphics, button.ClientRectangle);
        };
        button.Click += (_, _) => Navigate(page);
        navigation.Add(page, button);
        sidebar.Controls.Add(button, 0, row);
        pageSlot.Controls.Add(page);
    }

    private void Navigate(Panel current)
    {
        if (currentPage != current) previousPage = currentPage;
        currentPage = current;
        foreach (Control page in pageSlot.Controls) page.Visible = page == current;
        foreach (var button in navigation.Values) button.Invalidate();
        devices.Invalidate();
        if (current == assistancePage) RefreshLocalAddresses();
        if (current == assistancePage || current == directoryPage) RefreshHostStatus();
    }

    private Panel BuildDirectoryPage(Button addDevice, Panel mobilePage)
    {
        var cardContents = Stack(Heading(T("电脑互连"), 12),
            Note(T("在一台电脑上生成邀请，在另一台输入连接码。两端都可接收连接。")),
            Row(Action(T("连接另一台电脑"), () => ShowDirect(), primary: true),
                Action(T("邀请对方连接"), () => ShowDirect(incoming: true)), addDevice));
        cardContents.Padding = new Padding(16, 13, 12, 0);
        var dismiss = StyledButton("×");
        dismiss.Size = new Size(29, 27);
        dismiss.Anchor = AnchorStyles.Top;
        dismiss.Margin = new Padding(0, 6, 1, 0);
        dismiss.AccessibleName = T("关闭添加设备提示");
        dismiss.FlatAppearance.BorderSize = 0;
        var notice = Grid(2, 1);
        notice.BackColor = Color.White;
        notice.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 100));
        notice.ColumnStyles.Add(new ColumnStyle(SizeType.Absolute, 40));
        notice.Controls.Add(cardContents, 0, 0);
        notice.Controls.Add(dismiss, 1, 0);
        var banner = Sheet(notice);
        banner.Height = 120;
        banner.Dock = DockStyle.Top;

        var addAgain = Action(T("添加设备"), () => EditDevice());
        addAgain.Enabled = storageAvailable;
        addAgain.Visible = false;
        dismiss.Click += (_, _) => { banner.Hide(); addAgain.Show(); };
        var computers = FullWidthRow(deviceCount, addAgain);
        computers.Height = 43;
        computers.Padding = new Padding(0, 9, 0, 1);
        deviceCount.Margin = new Padding(0, 6, 0, 0);

        var mobileHeading = FixedHeading(T("⌄  手机 / 平板"), 11, 34);
        var mobile = DirectoryRow(T("连接手机或平板"), "", T("查看连接方式"), () => Navigate(mobilePage), "\uE8EA");
        return Page(T("全部设备"), banner, computers, directoryRows, mobileHeading, mobile);
    }

    private void UpdateDeviceDirectory()
    {
        devices.ItemHeight = Math.Clamp(Logical(34), 1, 255);
        devices.Visible = devices.Items.Count > 0;
        devices.Height = devices.ItemHeight * Math.Min(6, devices.Items.Count);
        deviceCount.Text = F("⌄  电脑 {0}", devices.Items.Count + 1);
        directoryRows.SuspendLayout();
        directoryStatus.Clear();
        while (directoryRows.Controls.Count > 0) directoryRows.Controls[0].Dispose();
        var scale = new SizeF(DeviceDpi / 96f, DeviceDpi / 96f);
        foreach (var entry in settings.Devices.AsEnumerable().Reverse())
        {
            directoryRows.Controls.Add(Spacer(6));
            directoryRows.Controls.Add(DirectoryRow(entry.Name, DeviceStatus(entry),
                entry.DirectId.HasValue ? T("进入桌面") : T("打开设备"), () =>
                {
                    if (entry.DirectId.HasValue) ShowDirect(saved: entry);
                    else OpenDevice(entry);
                }, device: entry));
        }
        directoryRows.Controls.Add(Spacer(6));
        directoryRows.Controls.Add(DirectoryRow(Environment.MachineName, T("本机"), T("管理"), () => Navigate(assistancePage)));
        foreach (Control row in directoryRows.Controls)
        {
            row.Dock = DockStyle.Top;
            row.Scale(scale);
        }
        directoryRows.Height = directoryRows.Controls.Cast<Control>().Sum(row => row.Height);
        directoryRows.ResumeLayout(performLayout: true);
    }

    private void OpenDevice(RemoteDevice entry)
    {
        devices.SelectedItem = entry;
        if (Selected is not null) Navigate(deviceDetails);
    }

    private Panel DirectoryRow(string name, string detail, string button, Action callback, string glyph = "\uE7F4", RemoteDevice? device = null)
    {
        var inside = Grid(4, 1);
        inside.BackColor = Color.White;
        inside.Padding = new Padding(14, 0, 14, 0);
        inside.ColumnStyles.Add(new ColumnStyle(SizeType.Absolute, 41));
        inside.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 100));
        inside.ColumnStyles.Add(new ColumnStyle(SizeType.AutoSize));
        inside.ColumnStyles.Add(new ColumnStyle(SizeType.AutoSize));
        var icon = new RoundedBadge
        {
            Text = glyph, Font = new Font("Segoe MDL2 Assets", 13f), BackColor = Accent, ForeColor = Color.White,
            TextAlign = ContentAlignment.MiddleCenter, Anchor = AnchorStyles.Left, Size = new Size(31, 31), Margin = Padding.Empty
        };
        var title = new Label { Text = name, AutoEllipsis = true, Dock = DockStyle.Fill, TextAlign = ContentAlignment.MiddleLeft, Margin = Padding.Empty };
        var description = new Label { Text = detail, AutoSize = true, Anchor = AnchorStyles.Left, ForeColor = Accent, Margin = new Padding(5, 0, 14, 0) };
        if (device is not null) directoryStatus[device] = description;
        var action = Action(button, callback);
        action.Anchor = AnchorStyles.Right;
        action.Margin = Padding.Empty;
        inside.Controls.Add(icon, 0, 0);
        inside.Controls.Add(title, 1, 0);
        inside.Controls.Add(description, 2, 0);
        inside.Controls.Add(action, 3, 0);
        title.Cursor = Cursors.Hand;
        title.Click += (_, _) => Guard(callback);
        var card = Sheet(inside);
        card.Height = 56;
        card.Dock = DockStyle.Top;
        card.Margin = new Padding(0, 0, 0, 7);
        return card;
    }

    private Panel BuildDeviceDetails()
    {
        selectedName.Font = new Font("Microsoft YaHei UI", 18f, FontStyle.Bold);
        selectedAddress.Padding = new Padding(7, 3, 7, 3);
        selectedAddress.Margin = new Padding(0, 4, 9, 0);
        var heading = Row(selectedAddress, selectedName);
        heading.Dock = DockStyle.Top;

        var image = new DesktopBanner { Dock = DockStyle.Top, Height = 242, Margin = Padding.Empty, Cursor = Cursors.Hand };
        connectButton.Text = T("进入桌面  →");
        connectButton.Width = 138;
        connectButton.BackColor = Color.Transparent;
        connectButton.FlatAppearance.BorderSize = 0;
        connectButton.FlatAppearance.MouseOverBackColor = Color.FromArgb(98, 45, 26);
        connectButton.FlatAppearance.MouseDownBackColor = Color.FromArgb(77, 33, 19);
        connectButton.Cursor = Cursors.Hand;
        connectButton.Anchor = AnchorStyles.None;
        var overlay = Grid(1, 3);
        overlay.BackColor = Color.Transparent;
        overlay.RowStyles.Add(new RowStyle(SizeType.Percent, 100));
        overlay.RowStyles.Add(new RowStyle(SizeType.Absolute, 45));
        overlay.RowStyles.Add(new RowStyle(SizeType.Absolute, 24));
        overlay.Controls.Add(connectButton, 0, 1);
        image.Controls.Add(overlay);
        overlay.Click += (_, _) => Guard(OpenRemoteDesktop);
        image.Click += (_, _) => Guard(OpenRemoteDesktop);

        var more = new ContextMenuStrip();
        var pairItem = more.Items.Add(T("首次配对"), null, (_, _) => Guard(Pair));
        more.Items.Add(T("连接设置"), null, (_, _) => Navigate(settingsPage));
        var editItem = more.Items.Add(T("编辑设备"), null, (_, _) => Guard(() => EditDevice(Selected)));
        more.Opening += (_, _) => pairItem.Visible = editItem.Visible = Selected is { DirectId: null };
        more.Items.Add(T("移除设备"), null, (_, _) => Guard(RemoveDevice));
        var strip = new RoundedPanel(14, CornerEdges.Bottom) { Dock = DockStyle.Top, Height = 51, BackColor = Color.White };
        var moreButton = ToolbarAction(T("⋯  更多"), null);
        moreButton.Click += (_, _) => more.Show(moreButton, new Point(0, moreButton.Height));
        moreButton.Disposed += (_, _) => more.Dispose();
        strip.Controls.Add(moreButton);

        var actionBar = Row(pairButton, checkButton, wakeButton);
        actionBar.Dock = DockStyle.Top;
        actionBar.Padding = new Padding(0, 12, 0, 0);
        return Page(null, heading, image, strip, actionBar);
    }

    private Panel BuildAssistancePage()
    {
        var toggle = new AssistanceSwitch
        {
            Text = T("允许远程协助"), AccessibleName = T("允许远程协助"), Anchor = AnchorStyles.Right,
            Margin = new Padding(5, 0, 0, 7), Size = new Size(UiText.Language == UiText.English ? 205 : 150, 26)
        };
        acceptAssistance = toggle;
        toggle.Click += async (_, _) =>
        {
            if (updatingAssistance) return;
            await ChangeHostState(toggle.Checked);
            RefreshHostStatus();
        };
        var localInfo = FullWidthRow(Heading(T("本设备"), 12), toggle);
        localInfo.Dock = DockStyle.Top;
        localInfo.Height = 33;
        localInfo.Padding = new Padding(15, 0, 13, 0);
        localStatus.Padding = new Padding(15, 0, 0, 3);
        localStatus.Dock = DockStyle.Top;
        localAddress.ForeColor = Ink;
        localAddress.Font = new Font("Microsoft YaHei UI", 14f, FontStyle.Bold);
        var localBody = ThreeColumns(Stack(Note(T("本设备地址")), localAddress),
            Stack(Note(T("配对验证")), Action(T("打开 PIN 页面"), () => Open(RemoteConnections.SunshineWeb + "pin"))),
            Stack(Action(T("复制并分享"), CopyLocalAddress), Action(T("本机管理"), () => Open(RemoteConnections.SunshineWeb))));
        localBody.Height = 103;
        localBody.Dock = DockStyle.Top;
        localBody.Padding = new Padding(0, 1, 15, 0);
        foreach (var column in localBody.Controls.OfType<FlowLayoutPanel>())
        {
            column.Padding = new Padding(15, 13, 0, 0);
            column.AutoScroll = false;
        }
        var localCard = SectionCard(178, localInfo, localStatus, Rule(), localBody);

        var address = new TextBox { PlaceholderText = T("地址或连接码"), Width = 186, MaxLength = DirectConnection.MaxCodeLength, Margin = Padding.Empty };
        var sendPair = Action(T("开始配对"), () => WithPartnerAddress(address, Pair));
        var sendConnect = Action(T("连接"), () =>
        {
            var code = address.Text.Trim();
            if (IsDesktopInvitation(code))
            {
                ShowDirect(invitation: code);
                address.Clear();
                return;
            }
            if (!RemoteConnections.TryNormalizeDirectAddress(code, out var host)) return;
            var device = settings.Devices.Find(entry => string.Equals(entry.Address, host, StringComparison.OrdinalIgnoreCase));
            Connect(device is null ? new RemoteDevice(host, host, "Desktop", "", "255.255.255.255") : device with { App = "Desktop" });
        }, primary: true);
        sendPair.Enabled = sendConnect.Enabled = false;
        address.TextChanged += (_, _) =>
        {
            var code = IsDesktopInvitation(address.Text.Trim());
            sendPair.Enabled = !code && RemoteConnections.TryNormalizeDirectAddress(address.Text, out _);
            sendConnect.Enabled = code || sendPair.Enabled;
        };
        address.KeyDown += (_, args) =>
        {
            if (args.KeyCode != Keys.Enter) return;
            args.SuppressKeyPress = true;
            if (sendConnect.Enabled) sendConnect.PerformClick();
        };
        var partnerBody = ThreeColumns(Stack(Note(T("伙伴的设备地址")), address), Stack(Note(T("首次连接")), sendPair), Stack(Note(T("已配对")), sendConnect));
        partnerBody.Dock = DockStyle.Top;
        partnerBody.Height = 96;
        foreach (var column in partnerBody.Controls.OfType<FlowLayoutPanel>())
        {
            column.Padding = new Padding(15, 11, 0, 0);
            column.AutoScroll = false;
        }
        var partnerHeading = Heading(T("远控伙伴设备"), 12);
        partnerHeading.Dock = DockStyle.Top;
        partnerHeading.Padding = new Padding(15, 0, 0, 0);
        var partnerHint = Note(T("粘贴对方的连接码即可连接。使用 IP 地址时，首次连接需配对。"));
        partnerHint.Dock = DockStyle.Top;
        partnerHint.Padding = new Padding(15, 0, 0, 4);
        var partnerCard = SectionCard(157, partnerHeading, partnerHint, Rule(), partnerBody);

        var diagnostics = Row(Action(T("邀请对方连接"), () => ShowDirect(incoming: true)),
            Action(T("本机网络地址"), () => Navigate(settingsPage)), Action(T("刷新状态"), RefreshHostStatus));
        diagnostics.Dock = DockStyle.Top;
        diagnostics.Height = 36;
        return Page(T("远程协助"), localCard, Spacer(16), partnerCard, Spacer(12), diagnostics);
    }

    private void UpdateAssistanceToggle(ServiceControllerStatus? service)
    {
        if (acceptAssistance is null) return;
        updatingAssistance = true;
        acceptAssistance.Checked = service == ServiceControllerStatus.Running;
        acceptAssistance.Enabled = service is ServiceControllerStatus.Running or ServiceControllerStatus.Stopped;
        updatingAssistance = false;
    }

    private void WithPartnerAddress(Control field, Action<string> callback)
    {
        if (RemoteConnections.TryNormalizeDirectAddress(field.Text, out var value)) callback(value);
    }

    private Panel BuildSettingsPage()
    {
        var languages = new ComboBox { DropDownStyle = ComboBoxStyle.DropDownList, Width = 184, AccessibleName = T("界面语言") };
        languages.Items.AddRange(["简体中文", "English"]);
        languages.SelectedIndex = UiText.Language == UiText.English ? 1 : 0;
        languages.SelectionChangeCommitted += (_, _) =>
        {
            var language = languages.SelectedIndex == 1 ? UiText.English : UiText.Chinese;
            if (language == UiText.Language) return;
            try
            {
                UiText.ChangeLanguage(language);
                ReopenForLanguage = true;
                Close();
            }
            catch (Exception error) when (error is IOException or UnauthorizedAccessException)
            {
                languages.SelectedIndex = UiText.Language == UiText.English ? 1 : 0;
                state.Text = T("无法保存语言设置。");
            }
        };
        localAddresses.BorderStyle = BorderStyle.FixedSingle;
        localAddresses.Width = 480;
        var signalOrigin = new TextBox { Width = 300, PlaceholderText = "https://connect.example.com", MaxLength = 300 };
        try { signalOrigin.Text = DirectConnection.ReadSignalOrigin(); }
        catch (Exception e) when (e is IOException or UnauthorizedAccessException) { state.Text = e.Message; }
        var saveSignal = Action(T("保存"), () =>
        {
            DirectConnection.SaveSignalOrigin(signalOrigin.Text);
            signalOrigin.Text = DirectConnection.ReadSignalOrigin();
            state.Text = T("信令设置已保存。新生成的固定设备邀请使用此设置。");
        });
        return Page(T("设置"), SectionCard(98, Stack(Heading(T("界面语言"), 12), languages)), Spacer(15),
            SectionCard(184, Stack(settingsLabel,
                Row(presetBox, desktopMouse), Row(playAudioOnHost), Row(Action(T("选择 Moonlight 路径"), ChooseMoonlight),
                    Action(T("打开 Moonlight"), () => Launch()), Action(T("下载 Moonlight"), () => Open(RemoteConnections.MoonlightDownload))))),
            Spacer(15), SectionCard(160, Stack(Heading(T("共享信令"), 12),
                Note(T("填写两端可访问的自建 HTTPS 地址以交换打洞参数。留空时使用本机邀请。")), Row(signalOrigin, saveSignal))),
            Spacer(15), SectionCard(230, Stack(Heading(T("本机网络地址"), 12), hostState, localAddresses,
                Row(Action(T("刷新地址"), RefreshLocalAddresses), startHostButton, stopHostButton))));
    }

    private Button ToolbarAction(string text, Action? callback)
    {
        var button = new Button { Text = text, BackColor = Color.White, ForeColor = Ink, FlatStyle = FlatStyle.Flat };
        button.Dock = DockStyle.Fill;
        button.Margin = Padding.Empty;
        button.FlatAppearance.BorderSize = 0;
        button.FlatAppearance.MouseOverBackColor = Tint;
        if (callback is not null) button.Click += (_, _) => Guard(callback);
        return button;
    }

    private void DrawDevice(object? sender, DrawItemEventArgs args)
    {
        if (args.Index < 0 || devices.Items[args.Index] is not RemoteDevice device) return;
        var bounds = args.Bounds;
        var selected = args.State.HasFlag(DrawItemState.Selected) && currentPage == deviceDetails;
        var scale = DeviceDpi / 96d;
        int Scale(int value) => (int)Math.Round(value * scale);
        using var background = new SolidBrush(selected ? RailSelected : Rail);
        using var iconBackground = new SolidBrush(Accent);
        using var pen = new Pen(Color.White, (float)(1.2 * scale));
        using var rail = new SolidBrush(Rail);
        args.Graphics.FillRectangle(rail, bounds);
        args.Graphics.SmoothingMode = SmoothingMode.AntiAlias;
        using var rowShape = RoundedPath(bounds, Scale(7), CornerEdges.All);
        args.Graphics.FillPath(background, rowShape);
        if (selected)
        {
            using var mark = RoundedPath(new Rectangle(1, bounds.Y + Scale(7), Scale(3), Scale(20)), Scale(2), CornerEdges.All);
            args.Graphics.FillPath(iconBackground, mark);
        }
        var tile = new Rectangle(bounds.X + Scale(29), bounds.Y + Scale(7), Scale(20), Scale(20));
        using var iconShape = RoundedPath(tile, Scale(4), CornerEdges.All);
        args.Graphics.FillPath(iconBackground, iconShape);
        var monitor = new Rectangle(tile.X + Scale(4), tile.Y + Scale(4), Scale(12), Scale(9));
        args.Graphics.DrawRectangle(pen, monitor);
        args.Graphics.DrawLine(pen, monitor.Left + Scale(3), monitor.Bottom + Scale(2), monitor.Right - Scale(3), monitor.Bottom + Scale(2));
        var textX = bounds.X + Scale(57);
        var textBounds = new Rectangle(textX, bounds.Y, Math.Max(1, bounds.Width - Scale(63)), bounds.Height);
        TextRenderer.DrawText(args.Graphics, device.Name, Font, textBounds, Ink, TextFormatFlags.VerticalCenter | TextFormatFlags.SingleLine | TextFormatFlags.EndEllipsis | TextFormatFlags.NoPrefix);
        args.DrawFocusRectangle();
    }

    private Panel Page(string? title, params Control[] contents)
    {
        var page = new Panel { Dock = DockStyle.Fill, BackColor = Canvas, AutoScroll = true, Padding = new Padding(38, 22, 38, 18), Margin = Padding.Empty };
        for (var i = contents.Length - 1; i >= 0; i--)
        {
            contents[i].Dock = DockStyle.Top;
            page.Controls.Add(contents[i]);
        }
        if (title is not null)
        {
            page.Controls.Add(FixedHeading(title, 20, 49));
        }
        return page;
    }

    private int Logical(int value) => (int)Math.Round(value * DeviceDpi / 96d);

    private static Label FixedHeading(string text, float size, int height) => new()
    {
        Text = text, Dock = DockStyle.Top, Height = height, AutoSize = false, ForeColor = Ink,
        Font = new Font("Microsoft YaHei UI", size, FontStyle.Bold), Margin = Padding.Empty,
        TextAlign = ContentAlignment.TopLeft
    };

    private static Panel SectionCard(int height, params Control[] sections)
    {
        var interior = new Panel { Dock = DockStyle.Fill, BackColor = Color.White, Padding = new Padding(0, 11, 0, 0), Margin = Padding.Empty };
        for (var i = sections.Length - 1; i >= 0; i--)
        {
            sections[i].Dock = sections[i].Dock == DockStyle.Fill ? DockStyle.Fill : DockStyle.Top;
            interior.Controls.Add(sections[i]);
        }
        var sheet = Sheet(interior);
        sheet.Height = height;
        sheet.Dock = DockStyle.Top;
        return sheet;
    }

    private static TableLayoutPanel FullWidthRow(Control first, params Control[] rest)
    {
        var row = Grid(rest.Length + 1, 1);
        row.Dock = DockStyle.Top;
        for (var i = 0; i <= rest.Length; i++)
        {
            row.ColumnStyles.Add(new ColumnStyle(i == 0 ? SizeType.Percent : SizeType.AutoSize, i == 0 ? 100 : 0));
            var control = i == 0 ? first : rest[i - 1];
            if (control is FlowLayoutPanel)
            {
                control.AutoSize = true;
                control.Dock = DockStyle.Fill;
            }
            else if (i == 0) control.Anchor = AnchorStyles.Left;
            row.Controls.Add(control, i, 0);
        }
        return row;
    }

    private static TableLayoutPanel ThreeColumns(Control first, Control second, Control third)
    {
        var row = Grid(3, 1);
        row.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 40));
        row.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 32));
        row.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 28));
        row.Controls.Add(first, 0, 0);
        row.Controls.Add(second, 1, 0);
        row.Controls.Add(third, 2, 0);
        return row;
    }

    private static TableLayoutPanel Grid(int columns, int rows) => new()
    {
        Dock = DockStyle.Fill, ColumnCount = columns, RowCount = rows, GrowStyle = TableLayoutPanelGrowStyle.FixedSize, Margin = Padding.Empty
    };

    private static Panel Sheet(Control content) => new RoundedPanel(13)
    {
        Dock = DockStyle.Fill, BackColor = Stroke, Padding = new Padding(1), Margin = Padding.Empty, Controls = { content }
    };

    private static Panel Spacer(int height) => new() { Height = height, Margin = Padding.Empty };
    private static Panel Rule() => new() { Height = 1, BackColor = Stroke, Margin = Padding.Empty };

    [Flags]
    private enum CornerEdges { Top = 1, Bottom = 2, All = Top | Bottom }

    private static GraphicsPath RoundedPath(Rectangle bounds, int radius, CornerEdges edges)
    {
        var path = new GraphicsPath();
        var size = Math.Min(radius * 2, Math.Min(bounds.Width, bounds.Height));
        if (size < 2) { path.AddRectangle(bounds); return path; }
        if (edges.HasFlag(CornerEdges.Top))
        {
            path.AddArc(bounds.Left, bounds.Top, size, size, 180, 90);
            path.AddArc(bounds.Right - size, bounds.Top, size, size, 270, 90);
        }
        else path.AddLine(bounds.Left, bounds.Top, bounds.Right, bounds.Top);
        if (edges.HasFlag(CornerEdges.Bottom))
        {
            path.AddArc(bounds.Right - size, bounds.Bottom - size, size, size, 0, 90);
            path.AddArc(bounds.Left, bounds.Bottom - size, size, size, 90, 90);
        }
        else path.AddLine(bounds.Right, bounds.Bottom, bounds.Left, bounds.Bottom);
        path.CloseFigure();
        return path;
    }

    private static void UpdateCorners(Control target, int radius, CornerEdges edges = CornerEdges.All)
    {
        if (target.Width < 2 || target.Height < 2) return;
        using var path = RoundedPath(target.ClientRectangle, (int)Math.Round(radius * target.DeviceDpi / 96d), edges);
        var previous = target.Region;
        target.Region = new Region(path);
        previous?.Dispose();
    }

    private class RoundedPanel : Panel
    {
        public RoundedPanel(int radius, CornerEdges edges = CornerEdges.All)
        {
            SizeChanged += (_, _) => UpdateCorners(this, radius, edges);
            DpiChangedAfterParent += (_, _) => UpdateCorners(this, radius, edges);
            HandleCreated += (_, _) => UpdateCorners(this, radius, edges);
        }
    }

    private sealed class RoundedButton : Button
    {
        public RoundedButton(int radius)
        {
            SizeChanged += (_, _) => UpdateCorners(this, radius);
            DpiChangedAfterParent += (_, _) => UpdateCorners(this, radius);
            HandleCreated += (_, _) => UpdateCorners(this, radius);
        }
    }

    private sealed class RoundedBadge : Label
    {
        public RoundedBadge()
        {
            SizeChanged += (_, _) => UpdateCorners(this, 6);
            DpiChangedAfterParent += (_, _) => UpdateCorners(this, 6);
            HandleCreated += (_, _) => UpdateCorners(this, 6);
        }
    }

    private sealed class DesktopBanner : RoundedPanel
    {
        private readonly Image? artwork = LoadArtwork();

        public DesktopBanner() : base(14, CornerEdges.Top) => DoubleBuffered = true;

        private static Image? LoadArtwork()
        {
            using var source = typeof(MainWindow).Assembly.GetManifestResourceStream("LinkDesk.DesktopBanner");
            if (source is null) return null;
            using var original = Image.FromStream(source);
            return new Bitmap(original);
        }

        protected override void OnPaintBackground(PaintEventArgs args)
        {
            if (Width < 2 || Height < 2) return;
            if (artwork is not null)
            {
                var scale = Math.Max(Width / (float)artwork.Width, Height / (float)artwork.Height);
                var width = artwork.Width * scale;
                var height = artwork.Height * scale;
                args.Graphics.InterpolationMode = InterpolationMode.HighQualityBicubic;
                args.Graphics.DrawImage(artwork, (Width - width) / 2, (Height - height) / 2, width, height);
                return;
            }
            using var gradient = new LinearGradientBrush(ClientRectangle, Color.FromArgb(244, 178, 135), Color.FromArgb(149, 49, 17), 18f);
            args.Graphics.FillRectangle(gradient, ClientRectangle);
        }

        protected override void Dispose(bool disposing)
        {
            if (disposing) artwork?.Dispose();
            base.Dispose(disposing);
        }
    }

    private sealed class AssistanceSwitch : CheckBox
    {
        protected override void OnPaint(PaintEventArgs args)
        {
            args.Graphics.Clear(Parent?.BackColor ?? Color.White);
            args.Graphics.SmoothingMode = SmoothingMode.AntiAlias;
            var scale = DeviceDpi / 96f;
            var trackWidth = 34 * scale;
            var trackHeight = 17 * scale;
            var track = new RectangleF(Width - trackWidth - 2 * scale, (Height - trackHeight) / 2, trackWidth, trackHeight);
            using var shape = new GraphicsPath();
            shape.AddArc(track.Left, track.Top, trackHeight, trackHeight, 90, 180);
            shape.AddArc(track.Right - trackHeight, track.Top, trackHeight, trackHeight, 270, 180);
            shape.CloseFigure();
            using var surface = new SolidBrush(Checked ? Accent : RailSelected);
            using var knob = new SolidBrush(Checked ? Color.White : Color.FromArgb(156, 135, 121));
            args.Graphics.FillPath(surface, shape);
            var inset = 3 * scale;
            var size = trackHeight - 2 * inset;
            args.Graphics.FillEllipse(knob, Checked ? track.Right - size - inset : track.Left + inset, track.Top + inset, size, size);
            var text = new Rectangle(0, 0, (int)track.Left - (int)(8 * scale), Height);
            TextRenderer.DrawText(args.Graphics, Text, Font, text, Enabled ? Ink : Muted,
                TextFormatFlags.Right | TextFormatFlags.VerticalCenter | TextFormatFlags.SingleLine | TextFormatFlags.EndEllipsis);
            if (Focused && ShowFocusCues) ControlPaint.DrawFocusRectangle(args.Graphics, ClientRectangle);
        }
    }
}
