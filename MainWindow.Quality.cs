using static LinkDesk.UiText;

namespace LinkDesk;

internal sealed record DesktopQuality(int Width, int Height, int Fps, int Mbps)
{
    public DesktopQuality Normalize() => new(Math.Clamp(Width, 320, 8192) & ~1,
        Math.Clamp(Height, 240, 8192) & ~1, Fps >= 132 ? 144 : ((Math.Clamp(Fps, 30, 120) + 15) / 30) * 30, Math.Clamp(Mbps, 1, 150));

    public StreamPreset Preset(string id, string label) =>
        new(id, label, $"{Width}x{Height}", Fps.ToString(), (Mbps * 1000).ToString());
}

internal sealed partial class MainWindow
{
    private Panel BuildQualityCard()
    {
        var custom = (settings.CustomQuality ?? new DesktopQuality(1920, 1080, 60, 30)).Normalize();
        presetBox.Items.AddRange([
            new DesktopQuality(1920, 1080, 60, 30).Preset("low-latency", T("默认 · 1080p60 / 30 Mbps")),
            new DesktopQuality(1920, 1080, 60, 6).Preset("low-bandwidth", T("省流 · 1080p60 / 6 Mbps")),
            new DesktopQuality(1280, 720, 30, 5).Preset("standard", T("标清 · 720p / 30 帧")),
            new DesktopQuality(1920, 1080, 60, 15).Preset("balanced", T("均衡 · 1080p / 60 帧")),
            new DesktopQuality(2560, 1440, 60, 24).Preset("high", T("高清 · 1440p / 60 帧")),
            new DesktopQuality(3840, 2160, 60, 40).Preset("ultra", T("超清 · 4K / 60 帧")),
            custom.Preset("custom", T("自定义"))
        ]);
        presetBox.SelectedItem = presetBox.Items.Cast<StreamPreset>()
            .FirstOrDefault(preset => preset.Id == settings.StreamPresetId) ?? presetBox.Items[0];
        presetBox.AccessibleName = T("画质预设");
        var automatic = new AssistanceSwitch { Text = T("动态码率"), Checked = settings.AdaptiveRate,
            Size = new Size(158, 32), Margin = new Padding(4, 3, 0, 0) };
        var width = Number(T("宽度"));
        var height = Number(T("高度"));
        var rate = Number(T("码率"));
        var rateLabel = Note("");
        var hint = Note("");
        var loading = false;
        var warned = false;

        var choices = new ComboBox
        {
            DropDownStyle = ComboBoxStyle.DropDownList, AccessibleName = T("帧率"), ForeColor = Ink
        };
        choices.Items.AddRange([30, 60, 90, 120, 144]);
        choices.SelectedIndexChanged += (_, _) => EditQuality();

        void UpdateHint()
        {
            rateLabel.Text = automatic.Checked ? T("上限 (Mbps)") : T("固定值 (Mbps)");
            hint.Text = !automatic.Checked ? T("使用固定目标码率。下次连接生效。")
                : int.TryParse(rate.Text, out var limit) && (limit < 3 || limit > 60) ? T("动态调节支持 3–60 Mbps，超出范围将使用设定值。")
                : T("网络变差时自动降低码率，恢复后逐步调高。需主机支持。");
        }

        void LoadPreset()
        {
            if (presetBox.SelectedItem is not StreamPreset preset) return;
            loading = true;
            var size = preset.Resolution.Split('x');
            width.Text = size[0];
            height.Text = size[1];
            choices.SelectedItem = int.Parse(preset.Fps);
            rate.Text = (int.Parse(preset.Bitrate) / 1000).ToString();
            loading = false;
            UpdateHint();
        }

        void Save()
        {
            if (presetBox.SelectedItem is not StreamPreset preset) return;
            UpdateHint();
            settings = settings with { StreamPresetId = preset.Id, CustomQuality = custom, AdaptiveRate = automatic.Checked };
            if (!storageAvailable) return;
            try { settings.Save(); }
            catch (Exception error) when (error is IOException or UnauthorizedAccessException)
            {
                if (warned) return;
                warned = true;
                MessageBox.Show(this, T("本次画质已选择，但无法保存到下次启动。"), Text,
                    MessageBoxButtons.OK, MessageBoxIcon.Warning);
            }
        }

        void EditQuality()
        {
            if (loading || choices.SelectedItem is not int fps || !int.TryParse(width.Text, out var w) || !int.TryParse(height.Text, out var h)
                || !int.TryParse(rate.Text, out var r)) return;
            var next = new DesktopQuality(w, h, fps, r).Normalize();
            if (presetBox.SelectedIndex == presetBox.Items.Count - 1 && next == custom) return;
            custom = next;
            int index = presetBox.Items.Count - 1;
            presetBox.Items[index] = custom.Preset("custom", T("自定义"));
            presetBox.SelectedIndex = index;
            Save();
        }

        LoadPreset();
        presetBox.SelectionChangeCommitted += (_, _) => { LoadPreset(); Save(); };
        automatic.CheckedChanged += (_, _) => Save();
        foreach (var input in new[] { width, height, rate })
        {
            input.KeyPress += (_, e) => e.Handled = !char.IsControl(e.KeyChar) && !char.IsAsciiDigit(e.KeyChar);
            input.KeyDown += (_, e) =>
            {
                if (e.KeyCode != Keys.Enter) return;
                e.SuppressKeyPress = true;
                SelectNextControl(input, true, true, true, true);
            };
            input.TextChanged += (_, _) => EditQuality();
            input.Validated += (_, _) => LoadPreset();
        }
        var fields = Grid(4, 2);
        fields.BackColor = Color.White;
        fields.AutoSize = true;
        fields.AutoSizeMode = AutoSizeMode.GrowAndShrink;
        fields.Dock = DockStyle.Top;
        fields.Margin = new Padding(0, 0, 0, 8);
        fields.RowStyles.Add(new RowStyle(SizeType.AutoSize));
        fields.RowStyles.Add(new RowStyle(SizeType.AutoSize));
        Field(0, Note(T("宽度")), width);
        Field(1, Note(T("高度")), height);
        Field(2, Note(T("帧率 (FPS)")), choices);
        Field(3, rateLabel, rate);
        return SettingsCard(Heading(T("控制其他电脑时的画质"), 14),
            Note(T("修改后自动保存，下次连接生效。不会限制手机或平板连接本机。")),
            Row(Editor(presetBox, 247), automatic),
            fields, hint, Row(desktopMouse, playAudioOnHost));

        static TextBox Number(string name) => new()
        {
            AccessibleName = name, MaxLength = 4, BorderStyle = BorderStyle.None, TextAlign = HorizontalAlignment.Center,
            ForeColor = Ink, Margin = Padding.Empty
        };
        void Field(int column, Label label, Control input)
        {
            fields.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 25));
            label.Margin = new Padding(3, 0, 3, 4);
            fields.Controls.Add(label, column, 0);
            var editor = Editor(input, 100);
            editor.Dock = DockStyle.Top;
            editor.Margin = new Padding(3, 3, column == 3 ? 3 : 9, 3);
            fields.Controls.Add(editor, column, 1);
        }
    }

    private static Panel Editor(Control input, int width)
    {
        if (input is ComboBox combo) combo.FlatStyle = FlatStyle.Flat;
        if (input is TextBox text) text.BorderStyle = BorderStyle.None;
        input.Dock = DockStyle.Top;
        input.BackColor = Canvas;
        var shell = new RoundedPanel(10)
        {
            Size = new Size(width, 32), BackColor = Canvas, Padding = new Padding(9, input is TextBox ? 7 : 4, 9, 0),
            Margin = new Padding(3), Controls = { input }
        };
        shell.Click += (_, _) => input.Focus();
        input.Enter += (_, _) => shell.BackColor = input.BackColor = RailSelected;
        input.Leave += (_, _) => shell.BackColor = input.BackColor = Canvas;
        if (input is ComboBox picker)
        {
            // Keep native keyboard and popup behaviour, with a rounded chevron on the surface.
            var arrow = new Label { Size = new Size(24, 24), Anchor = AnchorStyles.Top | AnchorStyles.Right,
                Left = width - 31, Top = 4, Cursor = Cursors.Hand, BackColor = Canvas };
            arrow.Paint += (_, e) =>
            {
                var g = e.Graphics;
                g.SmoothingMode = System.Drawing.Drawing2D.SmoothingMode.AntiAlias;
                float d = arrow.DeviceDpi / 96f;
                using var pen = new Pen(Ink, 1.6f * d) { StartCap = System.Drawing.Drawing2D.LineCap.Round,
                    EndCap = System.Drawing.Drawing2D.LineCap.Round, LineJoin = System.Drawing.Drawing2D.LineJoin.Round };
                g.DrawLines(pen, new PointF[] { new(8*d, 10*d), new(12*d, 14*d), new(16*d, 10*d) });
            };
            arrow.Click += (_, _) => { picker.Focus(); picker.DroppedDown = true; };
            shell.BackColorChanged += (_, _) => arrow.BackColor = shell.BackColor;
            shell.Controls.Add(arrow);
            arrow.BringToFront();
        }
        return shell;
    }
}
