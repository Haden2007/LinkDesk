using QRCoder;
using static LinkDesk.UiText;

namespace LinkDesk;

internal sealed partial class MainWindow
{
    private static void ShowInvitationQr(Form owner, TextBox source)
    {
        var invitation = source.Text;
        if (!DirectConnection.IsSignaledCode(invitation) || invitation.Length > 512) return;

        // Keep the full credential in memory, off the clipboard and away from web QR services.
        using var data = QRCodeGenerator.GenerateQrCode(invitation, QRCodeGenerator.ECCLevel.M);
        using var view = new Form
        {
            Text = T("扫码连接"), Icon = owner.Icon, Font = owner.Font, BackColor = Color.White,
            FormBorderStyle = FormBorderStyle.FixedDialog, ShowInTaskbar = false,
            MinimizeBox = false, MaximizeBox = false, StartPosition = FormStartPosition.CenterParent,
            ClientSize = new Size(392, 464), AutoScaleDimensions = new SizeF(96, 96),
            AutoScaleMode = AutoScaleMode.Dpi, KeyPreview = true
        };
        var canvas = new PictureBox { Dock = DockStyle.Fill, BackColor = Color.White };
        canvas.Paint += (_, e) =>
        {
            // QRCoder includes a four-module quiet zone. Never interpolate the edges.
            int n = data.ModuleMatrix.Count;
            int scale = Math.Min(canvas.ClientSize.Width, canvas.ClientSize.Height) / n;
            int x = (canvas.ClientSize.Width - n * scale) / 2;
            int y = (canvas.ClientSize.Height - n * scale) / 2;
            for (int row = 0; row < n; row++)
                for (int col = 0; col < n; col++)
                    if (data.ModuleMatrix[row][col])
                        e.Graphics.FillRectangle(Brushes.Black, x + col * scale, y + row * scale, scale, scale);
        };
        view.Controls.Add(canvas);
        view.Controls.Add(new Label {
            Dock = DockStyle.Top, Height = 56, TextAlign = ContentAlignment.MiddleCenter,
            ForeColor = Color.FromArgb(36, 38, 42), Text = T("打开鸿蒙 LinkDesk，选择「扫码连接」")
        });
        view.Controls.Add(new Label {
            Dock = DockStyle.Bottom, Height = 74, TextAlign = ContentAlignment.MiddleCenter,
            Padding = new Padding(14, 0, 14, 8), ForeColor = Color.FromArgb(150, 53, 19),
            Text = T("仅向可信设备展示。关闭二维码不会撤销连接码。")
        });
        using var hide = new System.Windows.Forms.Timer { Interval = 120000 };
        hide.Tick += (_, _) => view.Close();
        view.KeyDown += (_, e) => { if (e.KeyCode == Keys.Escape) view.Close(); };
        void CloseIfChanged(object? sender, EventArgs args)
        {
            if (source.Text != invitation || !owner.Visible) view.Close();
        }
        source.TextChanged += CloseIfChanged;
        owner.VisibleChanged += CloseIfChanged;
        try
        {
            hide.Start();
            view.ShowDialog(owner);
        }
        finally
        {
            source.TextChanged -= CloseIfChanged;
            owner.VisibleChanged -= CloseIfChanged;
        }
    }
}
