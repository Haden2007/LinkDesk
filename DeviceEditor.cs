using static LinkDesk.UiText;

using System.Net;
using System.Net.Sockets;

namespace LinkDesk;

internal sealed class DeviceEditor : Form
{
    private readonly TextBox name = new() { MaxLength = 80 };
    private readonly TextBox address = new() { MaxLength = 253 };
    private readonly TextBox app = new() { MaxLength = 160 };
    private readonly TextBox mac = new() { MaxLength = 17 };
    private readonly TextBox broadcast = new() { MaxLength = 15 };
    private readonly Label message = new() { AutoSize = true, ForeColor = Color.Firebrick };

    public RemoteDevice? Device { get; private set; }

    public DeviceEditor(RemoteDevice? entry)
    {
        SuspendLayout();
        Text = entry is null ? T("添加电脑") : T("编辑电脑");
        StartPosition = FormStartPosition.CenterParent;
        ClientSize = new Size(490, 320);
        AutoScaleDimensions = new SizeF(96, 96);
        AutoScaleMode = AutoScaleMode.Dpi;
        Font = new Font("Microsoft YaHei UI", 10f);
        FormBorderStyle = FormBorderStyle.FixedDialog;
        MaximizeBox = false;
        MinimizeBox = false;
        ShowInTaskbar = false;

        name.Text = entry?.Name ?? "";
        address.Text = entry?.Address ?? "";
        address.PlaceholderText = T("192.168.1.20 或主机名");
        app.Text = entry?.App ?? "Desktop";
        mac.Text = entry?.Mac ?? "";
        mac.PlaceholderText = T("可选，例如 00:11:22:33:44:55");
        broadcast.Text = entry?.Broadcast ?? "255.255.255.255";

        var fields = new TableLayoutPanel { Dock = DockStyle.Fill, Padding = new Padding(16), ColumnCount = 2, RowCount = 7 };
        fields.ColumnStyles.Add(new ColumnStyle(SizeType.Absolute, UiText.Language == UiText.English ? 145 : 122));
        fields.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 100));
        AddField(fields, 0, T("设备名称"), name);
        AddField(fields, 1, T("主机地址"), address);
        AddField(fields, 2, T("串流应用"), app);
        AddField(fields, 3, T("网卡 MAC"), mac);
        AddField(fields, 4, T("唤醒广播地址"), broadcast);
        fields.Controls.Add(message, 0, 5);
        fields.SetColumnSpan(message, 2);

        var save = MainWindow.StyledButton(T("保存"), primary: true);
        var cancel = MainWindow.StyledButton(T("取消"));
        cancel.DialogResult = DialogResult.Cancel;
        var actions = new FlowLayoutPanel { Dock = DockStyle.Fill, FlowDirection = FlowDirection.RightToLeft, AutoSize = true };
        actions.Controls.AddRange([save, cancel]);
        fields.Controls.Add(actions, 0, 6);
        fields.SetColumnSpan(actions, 2);
        Controls.Add(fields);
        AcceptButton = save;
        CancelButton = cancel;
        save.Click += (_, _) => Save();
        ResumeLayout(performLayout: true);
    }

    private static void AddField(TableLayoutPanel fields, int row, string label, TextBox field)
    {
        fields.RowStyles.Add(new RowStyle(SizeType.AutoSize));
        fields.Controls.Add(new Label { Text = label, AutoSize = true, Anchor = AnchorStyles.Left }, 0, row);
        field.Dock = DockStyle.Fill;
        field.Margin = new Padding(3, 4, 3, 8);
        fields.Controls.Add(field, 1, row);
    }

    private void Save()
    {
        var entry = new RemoteDevice(name.Text.Trim(), address.Text.Trim(), app.Text.Trim(), mac.Text.Trim(),
            string.IsNullOrWhiteSpace(broadcast.Text) ? "255.255.255.255" : broadcast.Text.Trim());
        if (entry.Name.Length == 0) { Invalid(name, T("请输入设备名称。")); return; }
        if (!RemoteConnections.TryNormalizeDirectAddress(entry.Address, out var normalized)) { Invalid(address, T("请输入 IP 地址、主机名或 LD6 直连码。")); return; }
        if (entry.App.Length == 0) { Invalid(app, T("请输入 Sunshine 中显示的应用名称，例如 Desktop。")); return; }
        if (entry.Mac.Length > 0 && !RemoteConnections.TryMac(entry.Mac, out _)) { Invalid(mac, T("请输入有效的网卡 MAC 地址。")); return; }
        if (!IPAddress.TryParse(entry.Broadcast, out var ip) || ip.AddressFamily != AddressFamily.InterNetwork || ip.ToString() != entry.Broadcast)
        {
            Invalid(broadcast, T("请输入 IPv4 广播地址。"));
            return;
        }

        Device = entry with { Address = normalized };
        DialogResult = DialogResult.OK;
    }

    private void Invalid(Control field, string text)
    {
        message.Text = text;
        field.Focus();
    }
}
