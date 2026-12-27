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

    private void BuildWorkspace()
    {
        assistancePage = BuildConnectionPage();
        directoryPage = BuildDirectoryPage();
        deviceDetails = BuildDeviceDetails();
        settingsPage = BuildSettingsPage();
        guidePage = BuildTutorialPage();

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

        var sidebar = Grid(1, 6);
        sidebar.BackColor = Rail;
        sidebar.Padding = new Padding(6, 18, 6, 0);
        sidebar.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 100));
        for (var i = 0; i < 2; i++) sidebar.RowStyles.Add(new RowStyle(SizeType.Absolute, 42));
        sidebar.RowStyles.Add(new RowStyle(SizeType.AutoSize));
        sidebar.RowStyles.Add(new RowStyle(SizeType.Percent, 100));
        sidebar.RowStyles.Add(new RowStyle(SizeType.Absolute, 39));
        sidebar.RowStyles.Add(new RowStyle(SizeType.Absolute, 47));

        devices.DrawMode = DrawMode.OwnerDrawFixed;
        devices.ItemHeight = 34;
        devices.BackColor = Rail;
        devices.DrawItem += DrawDevice;
        devices.AccessibleName = T("已保存的设备");
        devices.Dock = DockStyle.Top;
        devices.Margin = Padding.Empty;
        sidebar.Controls.Add(devices, 0, 2);
        AddNavigation(sidebar, 0, assistancePage, T("远程连接"), "\uE8A7");
        AddNavigation(sidebar, 1, directoryPage, T("全部设备"), "\uE80A");
        AddNavigation(sidebar, 4, guidePage, T("使用说明"), "\uE897");
        AddNavigation(sidebar, 5, settingsPage, T("设置"), "\uE713");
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
        Navigate(assistancePage);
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
        caption.Controls.Add(CaptionAction("\uE72B", T("返回"), () => Navigate(previousPage ?? assistancePage)), 0, 0);
        caption.Controls.Add(appIcon, 1, 0);
        caption.Controls.Add(name, 2, 0);
        caption.Controls.Add(CaptionAction("\uE72C", T("刷新"), () => { RefreshHostStatus(); _ = RefreshDeviceStatusAsync(restart: true); }), 3, 0);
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
        var button = new RoundedButton(18)
        {
            Text = icon, Font = new Font("Segoe MDL2 Assets", 11f), AccessibleName = name, Dock = DockStyle.Fill,
            Margin = new Padding(4, 5, 4, 5), FlatStyle = FlatStyle.Flat, BackColor = Rail, ForeColor = Ink, UseVisualStyleBackColor = false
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

    private void AddNavigation(TableLayoutPanel sidebar, int row, Panel page, string text, string glyph)
    {
        var button = new RoundedButton(15)
        {
            Text = text, AccessibleName = text, Dock = DockStyle.Fill, Margin = new Padding(0, 0, 0, 3),
            FlatStyle = FlatStyle.Flat, UseVisualStyleBackColor = false, ForeColor = Rail, BackColor = Rail
        };
        button.FlatAppearance.BorderSize = 0;
        button.FlatAppearance.MouseOverBackColor = RailSelected;
        button.Selected = () => page == currentPage;
        button.PaintContent = args =>
        {
            var active = page == currentPage;
            var unit = DeviceDpi / 96f;
            var iconX = (int)(13 * unit);
            if (active)
            {
                using var strip = new SolidBrush(Accent);
                var mark = new Rectangle((int)(5 * unit), button.Height / 3,
                    Math.Max(2, (int)(3 * unit)), button.Height / 3);
                using var path = RoundedPath(mark, mark.Width, CornerEdges.All);
                args.Graphics.FillPath(strip, path);
            }
            using var icon = new Font("Segoe MDL2 Assets", 11f);
            var flags = TextFormatFlags.VerticalCenter | TextFormatFlags.Left | TextFormatFlags.NoPrefix;
            TextRenderer.DrawText(args.Graphics, glyph, icon, new Rectangle(iconX, 0, (int)(22 * unit), button.Height), active ? Accent : Ink, flags);
            var textX = iconX + (int)(26 * unit);
            TextRenderer.DrawText(args.Graphics, text, Font, new Rectangle(textX, 0, button.Width - textX, button.Height), Ink, flags);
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
        if (current == assistancePage || current == directoryPage) RefreshHostStatus();
    }

    private Panel BuildDirectoryPage()
    {
        deviceCount.Padding = new Padding(0, 4, 0, 8);
        return Page(T("全部设备"), deviceCount, directoryRows);
    }

    private void UpdateDeviceDirectory()
    {
        devices.ItemHeight = Math.Clamp(Logical(34), 1, 255);
        devices.Visible = devices.Items.Count > 0;
        devices.Height = devices.ItemHeight * Math.Min(6, devices.Items.Count);
        deviceCount.Text = F("共 {0} 台电脑", devices.Items.Count + 1);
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
        var inside = Grid(6, 1);
        inside.ColumnStyles.Add(new ColumnStyle(SizeType.Absolute, 41));
        inside.BackColor = Color.White;
        inside.Padding = new Padding(8, 0, 8, 0);
        inside.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 100));
        inside.ColumnStyles.Add(new ColumnStyle(SizeType.AutoSize));
        inside.ColumnStyles.Add(new ColumnStyle(SizeType.AutoSize));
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
        if (device is not null)
        {
            var watch = Action(T("仅观看"), () => OpenDesktop(device, viewOnly: true));
            watch.Anchor = AnchorStyles.Right;
            if (device.DirectId.HasValue)
            {
                var talk = Action(T("仅语音"), () => ShowDirect(saved: device, callOnly: true));
                talk.Anchor = AnchorStyles.Right;
                inside.Controls.Add(talk, 3, 0);
            }
            inside.Controls.Add(watch, 4, 0);
        }
        inside.Controls.Add(action, 5, 0);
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
        more.Items.Add(T("连接设置"), null, (_, _) => Navigate(settingsPage));
        var editItem = more.Items.Add(T("编辑设备"), null, (_, _) => Guard(() => EditDevice(Selected)));
        more.Opening += (_, _) => editItem.Visible = storageAvailable && Selected is { DirectId: null };
        more.Items.Add(T("移除设备"), null, (_, _) => Guard(RemoveDevice));
        var strip = new RoundedPanel(14, CornerEdges.Bottom) { Dock = DockStyle.Top, Height = 51, BackColor = Color.White };
        var moreButton = ToolbarAction(T("⋯  更多"), null);
        moreButton.Click += (_, _) => more.Show(moreButton, new Point(0, moreButton.Height));
        moreButton.Disposed += (_, _) => more.Dispose();
        strip.Controls.Add(moreButton);

        var actionBar = Row(watchButton, checkButton, wakeButton);
        actionBar.Dock = DockStyle.Top;
        actionBar.Padding = new Padding(0, 12, 0, 0);
        return Page(null, heading, image, strip, actionBar);
    }

    private Panel BuildConnectionPage()
    {
        var toggle = new AssistanceSwitch
        {
            Text = T("允许被控"), AccessibleName = T("允许被控"), Anchor = AnchorStyles.Right,
            Margin = Padding.Empty, Size = new Size(UiText.Language == UiText.English ? 205 : 132, 26)
        };
        acceptAssistance = toggle;
        toggle.Click += async (_, _) =>
        {
            if (updatingAssistance) return;
            await ChangeHostState(toggle.Checked);
            RefreshHostStatus();
        };
        var machine = Heading(Environment.MachineName, 12);
        machine.AutoSize = false;
        machine.AutoEllipsis = true;
        machine.Margin = Padding.Empty;
        machine.TextAlign = ContentAlignment.MiddleLeft;
        var identity = FullWidthRow(machine, toggle);
        machine.Dock = DockStyle.Fill;
        identity.Height = 38;
        identity.Padding = new Padding(14, 0, 14, 0);
        localStatus.Padding = new Padding(14, 0, 0, 0);
        var localCard = SectionCard(86, identity, localStatus);

        var invite = Action(T("邀请连接"), () => ShowDirect(incoming: true), primary: true);
        invite.Size = new Size(152, 39);
        var hero = new ConnectionArt { Height = 168, Padding = new Padding(24, 21, 20, 0) };
        var headline = FixedHeading(T("连接到这台电脑"), 16, 37);
        var subtitle = FixedHeading(T("向可信设备展示二维码，或分享连接码。"), 10, 43);
        subtitle.Font = Font;
        subtitle.ForeColor = Muted;
        var experimental = Action(T("iroh 实验"), ShowIrohInvitation);
        experimental.Size = new Size(116, 39);
        var heroButtons = Row(invite, experimental);
        heroButtons.AutoSize = false;
        heroButtons.Height = 42;
        heroButtons.Dock = DockStyle.Top;
        heroButtons.BackColor = headline.BackColor = subtitle.BackColor = Color.Transparent;
        hero.Controls.AddRange([heroButtons, subtitle, headline]);

        var partner = new TextBox
        {
            AccessibleName = T("输入连接码"),
            Dock = DockStyle.Fill, MaxLength = DirectConnection.MaxCodeLength, BorderStyle = BorderStyle.None,
            BackColor = Canvas, ForeColor = Ink, UseSystemPasswordChar = true, Margin = Padding.Empty
        };
        void JoinByCode(bool viewOnly, bool call = false)
        {
            var code = partner.Text.Trim();
            if (!DirectConnection.IsSignaledCode(code))
            {
                state.Text = T("请粘贴完整的 LinkDesk 连接码。");
                partner.Focus();
                return;
            }
            if (call && !code.StartsWith("LD-F-", StringComparison.Ordinal))
            {
                state.Text = T("仅语音需要两台新版电脑和普通固定连接码。");
                return;
            }
            ShowDirect(invitation: code, watchOnly: viewOnly, callOnly: call);
            partner.Clear();
        }
        var connect = Action(T("连接"), () => JoinByCode(false), primary: true);
        var watch = Action(T("仅观看"), () => JoinByCode(true));
        watch.Size = new Size(96, 39);
        watch.Margin = new Padding(12, 0, 0, 0);
        watch.Anchor = AnchorStyles.Right;
        connect.Size = new Size(96, 39);
        connect.Margin = new Padding(12, 0, 0, 0);
        connect.Anchor = AnchorStyles.Right;
        partner.KeyDown += (_, args) =>
        {
            if (args.KeyCode != Keys.Enter) return;
            args.SuppressKeyPress = true;
            connect.PerformClick();
        };
        var field = new RoundedPanel(9)
        {
            BackColor = Canvas, Padding = new Padding(12, 10, 12, 10), Margin = Padding.Empty,
            Controls = { partner }
        };
        var hint = new Label
        {
            Dock = DockStyle.Left, Text = T("连接码"), ForeColor = Muted,
            Width = UiText.Language == UiText.English ? 56 : 66, TextAlign = ContentAlignment.MiddleLeft,
            Margin = Padding.Empty, Cursor = Cursors.IBeam
        };
        field.Controls.Add(hint);
        hint.Click += (_, _) => partner.Focus();
        field.Click += (_, _) => partner.Focus();
        var talk = Action(T("仅语音"), () => JoinByCode(false, true));
        talk.Size = new Size(UiText.Language == UiText.English ? 106 : 88, 39);
        talk.Anchor = AnchorStyles.Right;
        talk.Margin = new Padding(8, 0, 0, 0);
        var entry = FullWidthRow(field, talk, watch, connect);
        entry.RowStyles.Add(new RowStyle(SizeType.Percent, 100));
        field.Height = 40;
        field.Dock = DockStyle.Fill;
        entry.Height = 40;
        entry.Padding = new Padding(16, 0, 16, 0);
        var title = FixedHeading(T("连接其他电脑"), 13, 44);
        title.Padding = new Padding(15, 6, 0, 0);
        var partnerCard = SectionCard(120, title, entry);
        return Page(T("远程连接"), hero, Spacer(14), partnerCard, Spacer(14), localCard);
    }

    private void UpdateAssistanceToggle(ServiceControllerStatus? service)
    {
        if (acceptAssistance is null) return;
        updatingAssistance = true;
        acceptAssistance.Checked = service == ServiceControllerStatus.Running;
        acceptAssistance.Enabled = service is ServiceControllerStatus.Running or ServiceControllerStatus.Stopped;
        updatingAssistance = false;
    }

    internal static void BindInterfaceLanguage(ComboBox languages, string current, Func<bool> sessionInUse,
        Action<string> apply, Action<string> notify)
    {
        languages.Items.AddRange(["简体中文", "English"]);
        int original = current == UiText.English ? 1 : 0;
        languages.SelectedIndex = original;
        // Programmatic rollback does not raise SelectionChangeCommitted.
        languages.SelectionChangeCommitted += (_, _) =>
        {
            if (languages.SelectedIndex == original || languages.SelectedIndex < 0) return;
            if (sessionInUse())
            {
                languages.SelectedIndex = original;
                notify(T("请先结束连接或取消语音授权，再切换界面语言。"));
                return;
            }
            try { apply(languages.SelectedIndex == 1 ? UiText.English : UiText.Chinese); }
            catch (Exception error) when (error is IOException or UnauthorizedAccessException or System.Security.SecurityException)
            {
                languages.SelectedIndex = original;
                notify(T("无法保存语言设置。"));
            }
        };
    }

    private Panel BuildSettingsPage()
    {
        var languages = new ComboBox { DropDownStyle = ComboBoxStyle.DropDownList, Width = 184, AccessibleName = T("界面语言") };
        BindInterfaceLanguage(languages, UiText.Language, SessionInUse, language =>
        {
            UiText.ChangeLanguage(language);
            ReopenForLanguage = true;
            Close();
        }, message => state.Text = message);
        var fallback = new AssistanceSwitch { Text = T("自动尝试 iroh 备用连接"), Checked = DirectConnection.AllowFallback,
            Enabled = !DirectConnection.DirectOnlyManaged, Size = new Size(305, 32) };
        fallback.CheckedChanged += (_, _) =>
        {
            if (fallback.Checked == DirectConnection.AllowFallback) return;
            try
            {
                DirectConnection.SetFallback(fallback.Checked);
                state.Text = T("备用连接设置已保存。重启 LinkDesk 后对已有邀请生效。");
            }
            catch (Exception e) when (e is IOException or UnauthorizedAccessException)
            {
                fallback.Checked = DirectConnection.AllowFallback;
                state.Text = T("无法保存备用连接设置。");
            }
        };
        var signalOrigin = new TextBox { Width = 240, UseSystemPasswordChar = true, PlaceholderText = "https://connect.example.com", MaxLength = 300 };
        try { signalOrigin.Text = DirectConnection.ReadSignalOrigin(); }
        catch (Exception e) when (e is IOException or UnauthorizedAccessException) { state.Text = e.Message; }
        var showSignal = new AssistanceSwitch { Text = T("显示地址"), Size = new Size(142, 30), Margin = new Padding(4, 5, 0, 0) };
        showSignal.CheckedChanged += (_, _) => signalOrigin.UseSystemPasswordChar = !showSignal.Checked;
        var saveSignal = Action(T("保存"), () =>
        {
            DirectConnection.SaveSignalOrigin(signalOrigin.Text);
            signalOrigin.Text = DirectConnection.ReadSignalOrigin();
            state.Text = T("信令设置已保存。新生成的固定设备邀请使用此设置。");
        });
        return Page(T("设置"), SettingsCard(Heading(T("界面语言"), 12), Row(Editor(languages, 200))), Spacer(15),
            BuildQualityCard(),
            Spacer(15), SettingsCard(Heading(T("语音与麦克风"), 12),
                Note(T("共享模式允许其他应用同时使用麦克风。仅影响 LinkDesk 语音，下次通话生效。")),
                Row(Action(T("通话设备"), () => ShowVoiceDevices(this)))),
            Spacer(15), SettingsCard(Heading(T("高级网络设置"), 12),
                Note(T("已内置信令服务。留空保存可恢复默认地址，仅对新邀请生效。")), Row(Editor(signalOrigin, 220), saveSignal, showSignal),
                Row(fallback),
                Note(T("两台新版电脑直连失败时，可通过 iroh 公共中继传输加密数据。仅供测试，重启后对已有邀请生效。")),
                Row(Action(T("自建中继"), ShowRelay))));
    }

    // The page owns scrolling. An inner scroll bar can cover the last field
    // when a localized hint wraps at the minimum window width.
    private static Panel SettingsCard(params Control[] rows)
    {
        var table = Grid(1, rows.Length);
        table.BackColor = Color.White;
        table.Dock = DockStyle.Top;
        table.AutoSize = true;
        table.AutoSizeMode = AutoSizeMode.GrowAndShrink;
        table.Padding = new Padding(20, 19, 16, 12);
        table.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 100));
        for (int i = 0; i < rows.Length; i++)
        {
            table.RowStyles.Add(new RowStyle(SizeType.AutoSize));
            if (rows[i] is FlowLayoutPanel row)
            {
                row.Dock = DockStyle.Top;
                row.WrapContents = true;
            }
            table.Controls.Add(rows[i], 0, i);
        }
        var sheet = Sheet(table);
        sheet.Dock = DockStyle.Top;
        void Fit() => sheet.Height = table.Height + sheet.Padding.Vertical;
        table.SizeChanged += (_, _) => Fit();
        sheet.PaddingChanged += (_, _) => Fit();
        Fit();
        return sheet;
    }

    private Button ToolbarAction(string text, Action? callback)
    {
        var button = new RoundedButton(16) { Text = text, BackColor = Color.White, ForeColor = Ink, FlatStyle = FlatStyle.Flat };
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
        var interior = new Panel { Dock = DockStyle.Fill, BackColor = Color.White, Padding = new Padding(0, 5, 0, 0), Margin = Padding.Empty };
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

    private sealed class BufferedGrid : TableLayoutPanel
    {
        public BufferedGrid() => DoubleBuffered = ResizeRedraw = true;
    }

    private static TableLayoutPanel Grid(int columns, int rows) => new BufferedGrid()
    {
        Dock = DockStyle.Fill, ColumnCount = columns, RowCount = rows, GrowStyle = TableLayoutPanelGrowStyle.FixedSize, Margin = Padding.Empty
    };

    private static Panel Sheet(Control content) => new SheetFrame { Controls = { content } };

    private sealed class SheetFrame : Panel
    {
        public SheetFrame()
        {
            Dock = DockStyle.Fill;
            Margin = Padding.Empty;
            BackColor = Canvas;
            DoubleBuffered = ResizeRedraw = true;
            // Leave the curved stroke outside the rectangular child HWND.
            Padding = new Padding(7);
        }

        protected override void OnPaint(PaintEventArgs e)
        {
            if (Width < 5 || Height < 5) return;
            var g = e.Graphics;
            g.SmoothingMode = SmoothingMode.AntiAlias;
            var width = LogicalToDeviceUnits(1);
            var bounds = Rectangle.Inflate(ClientRectangle, -width, -width);
            using var shape = RoundedPath(bounds, LogicalToDeviceUnits(13), CornerEdges.All);
            using var outline = new Pen(Stroke, width);
            g.FillPath(Brushes.White, shape);
            g.DrawPath(outline, shape);
        }
    }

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
            DoubleBuffered = true;
            SizeChanged += (_, _) => UpdateCorners(this, radius, edges);
            DpiChangedAfterParent += (_, _) => UpdateCorners(this, radius, edges);
            HandleCreated += (_, _) => UpdateCorners(this, radius, edges);
        }
    }

    // Paint the full rectangle, including the pixels outside the rounded shape.
    // A window region clips the antialiasing and exposes stale edge pixels.
    private sealed class RoundedButton : Button
    {
        private readonly int radius;
        private bool hovered;
        private bool pressed;
        internal Func<bool>? Selected;
        internal Action<PaintEventArgs>? PaintContent;

        public RoundedButton(int radius)
        {
            this.radius = radius;
            DoubleBuffered = ResizeRedraw = true;
            Cursor = Cursors.Hand;
            MouseEnter += (_, _) => { hovered = true; Invalidate(); };
            MouseLeave += (_, _) => { hovered = false; Invalidate(); };
            MouseDown += (_, args) => { pressed = args.Button == MouseButtons.Left; Invalidate(); };
            MouseCaptureChanged += (_, _) => { pressed = false; Invalidate(); };
            MouseUp += (_, _) => { pressed = false; Invalidate(); };
            KeyDown += (_, args) => { if (args.KeyCode == Keys.Space) { pressed = true; Invalidate(); } };
            KeyUp += (_, _) => { pressed = false; Invalidate(); };
            LostFocus += (_, _) => { pressed = false; Invalidate(); };
        }

        protected override void OnPaint(PaintEventArgs e)
        {
            if (Width < 5 || Height < 5) return;
            var g = e.Graphics;
            g.Clear(Parent?.BackColor is { A: 255 } color ? color : Canvas);
            if (Parent is { BackColor.A: < 255 } parent)
            {
                var state = g.Save();
                g.TranslateTransform(-Left, -Top);
                using var parentArgs = new PaintEventArgs(g, Bounds);
                InvokePaintBackground(parent, parentArgs);
                g.Restore(state);
            }
            g.SmoothingMode = SmoothingMode.AntiAlias;
            var selected = Selected?.Invoke() == true;
            var fill = Enabled ? BackColor : Color.FromArgb(243, 236, 231);
            if (Enabled && (hovered || pressed || selected))
            {
                fill = FlatAppearance.MouseOverBackColor;
                if (fill.IsEmpty) fill = Tint;
                if (pressed) fill = FlatAppearance.MouseDownBackColor.IsEmpty ?
                    ControlPaint.Dark(fill, 0.06f) : FlatAppearance.MouseDownBackColor;
            }
            int inset = Math.Max(1, LogicalToDeviceUnits(1));
            using var shape = RoundedPath(Rectangle.Inflate(ClientRectangle, -inset, -inset),
                LogicalToDeviceUnits(radius), CornerEdges.All);
            using var brush = new SolidBrush(fill);
            g.FillPath(brush, shape);
            if (FlatAppearance.BorderSize > 0 && Enabled && BackColor != Accent)
            {
                using var edge = new Pen(hovered ? Accent : Stroke, LogicalToDeviceUnits(1));
                g.DrawPath(edge, shape);
            }
            if (PaintContent is not null) PaintContent(e);
            else TextRenderer.DrawText(g, Text, Font, ClientRectangle, Enabled ? ForeColor : Muted,
                TextFormatFlags.VerticalCenter | TextFormatFlags.HorizontalCenter | TextFormatFlags.SingleLine |
                TextFormatFlags.EndEllipsis | TextFormatFlags.NoPrefix);
            if (!Focused || !ShowFocusCues) return;
            var offset = LogicalToDeviceUnits(4);
            using var ring = RoundedPath(Rectangle.Inflate(ClientRectangle, -offset, -offset),
                Math.Max(1, LogicalToDeviceUnits(radius) - offset), CornerEdges.All);
            using var focus = new Pen(BackColor == Accent ? Color.White : Accent, LogicalToDeviceUnits(1));
            g.DrawPath(focus, ring);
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
