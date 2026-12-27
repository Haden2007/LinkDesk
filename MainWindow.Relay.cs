using System.ComponentModel;
using ServiceControllerStatus = System.ServiceProcess.ServiceControllerStatus;
using System.Text.Json;
using static LinkDesk.UiText;

namespace LinkDesk;

internal sealed partial class MainWindow
{
    private void ShowRelay()
    {
        if (ClosingAccess) return;
        using var dialog = new Form
        {
            Text = T("LinkDesk 自建中继"),
            StartPosition = FormStartPosition.CenterParent,
            FormBorderStyle = FormBorderStyle.FixedDialog,
            ClientSize = new Size(565, 380),
            MaximizeBox = false,
            MinimizeBox = false,
            Font = Font,
            BackColor = Canvas
        };
        dialog.SuspendLayout();
        var display = new TextBox { ReadOnly = true, Dock = DockStyle.Fill, Text = relay.ActiveCode ?? "" };
        var input = new TextBox { Dock = DockStyle.Fill, MaxLength = 60, PlaceholderText = "LD-…" };
        var notice = Note("");
        notice.Dock = DockStyle.Fill;
        var busy = false;
        dialog.FormClosing += (_, args) => args.Cancel = busy;

        Button RelayAction(string text, Action callback, bool primary = false)
        {
            var button = Action(text, callback, primary);
            button.AutoSize = true;
            button.AutoSizeMode = AutoSizeMode.GrowAndShrink;
            button.MinimumSize = new Size(0, 36);
            button.Padding = new Padding(10, 5, 10, 5);
            return button;
        }

        async Task RunAsync(Func<Task> action)
        {
            if (busy || ClosingAccess) return;
            busy = true;
            notice.Text = T("正在建立中继连接…");
            try { await action(); }
            catch (Exception error) when (error is ArgumentException or IOException or UnauthorizedAccessException
                or InvalidOperationException or Win32Exception or JsonException
                or System.Xml.XmlException or HttpRequestException or OperationCanceledException or TimeoutException)
            {
                notice.Text = error switch
                {
                    JsonException => T("中继配置文件格式无效。"),
                    HttpRequestException or OperationCanceledException or System.Xml.XmlException =>
                        T("无法访问被控端。请确认连接码有效且对方正在共享。"),
                    TimeoutException => T("中继启动超时。请检查服务器和本机端口。"),
                    _ => error.Message
                };
            }
            finally { busy = false; }
        }

        var receiveControls = Row(
            RelayAction(T("生成连接码"), async () => await RunAsync(async () =>
            {
                if (RemoteConnections.GetHostServiceStatus() != ServiceControllerStatus.Running)
                    throw new InvalidOperationException(T("请先在「远程连接」开启「允许被控」。"));
                var generation = sessions.Generation;
                startingRelayShare = true;
                try
                {
                    ReceivingControl();
                    var code = await sessions.TrackAsync(relay.ShareAsync());
                    if (Exiting || !sessions.CanComplete(generation) || dialog.IsDisposed)
                    {
                        relay.StopSharing();
                        return;
                    }
                    display.Text = code;
                    notice.Text = T("连接码已生成。请只分享给你信任的人。");
                }
                finally { startingRelayShare = false; }
            }), primary: true),
            RelayAction(T("复制连接码"), () =>
            {
                if (relay.ActiveCode is { } ticket) Clipboard.SetText(ticket);
            }),
            RelayAction(T("停止共享"), () =>
            {
                if (busy) return;
                try { relay.StopSharing(); }
                catch (InvalidOperationException) { notice.Text = T("无法停止中继，请重试。"); return; }
                display.Clear();
                notice.Text = T("已停止共享。");
            }));
        Task OpenRelayDesktopAsync(bool viewOnly) => RunAsync(async () =>
        {
            if (presetBox.SelectedItem is not StreamPreset preset) return;
            var profile = await sessions.TrackAsync(relay.OpenAsync(input.Text));
            if (Exiting || dialog.IsDisposed) return;
            revokeAgentAccess?.Invoke();
            var target = new RemoteDevice(T("中继设备"), RelayConnections.VisitorAddress, "Desktop", "", "255.255.255.255");
            RelayConnections.LaunchStreamer(profile, RemoteConnections.StreamArguments(target, preset,
                desktopMouse.Checked, playAudioOnHost.Checked, settings.AdaptiveRate, viewOnly));
            notice.Text = T(viewOnly ? "仅观看 · 不发送键鼠输入。按 Esc 退出画面，按 F11 切换全屏。" : "中继已建立，正在打开远程桌面。");
        });
        var viewControls = Row(
            RelayAction(T("用连接码配对"), async () => await RunAsync(async () =>
            {
                var profile = await sessions.TrackAsync(relay.OpenAsync(input.Text));
                if (Exiting || dialog.IsDisposed) return;
                revokeAgentAccess?.Invoke();
                RelayConnections.LaunchStreamer(profile, "pair", "--", RelayConnections.VisitorAddress);
                notice.Text = T("中继已建立。请在被控电脑批准首次配对。");
            }), primary: true),
            RelayAction(T("仅观看"), async () => await OpenRelayDesktopAsync(true)),
            RelayAction(T("进入远程桌面"), async () => await OpenRelayDesktopAsync(false)));
        viewControls.WrapContents = true;
        var configure = RelayAction(T("导入中继配置"), async () => await RunAsync(() =>
        {
            using var picker = new OpenFileDialog { Filter = "JSON (*.json)|*.json", CheckFileExists = true };
            if (picker.ShowDialog(dialog) == DialogResult.OK)
            {
                if (relay.ActiveCode is not null)
                    throw new InvalidOperationException(T("请先停止共享，再更换中继设置。"));
                RelayConnections.ImportConfiguration(picker.FileName);
                notice.Text = T("已导入中继配置。");
            }
            else notice.Text = "";
            return Task.CompletedTask;
        }));
        var content = new TableLayoutPanel
        {
            Dock = DockStyle.Top,
            AutoSize = true,
            AutoSizeMode = AutoSizeMode.GrowAndShrink,
            ColumnCount = 1,
            Padding = new Padding(16, 14, 16, 12)
        };
        content.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 100));
        Control[] rows = [Heading(T("在这台电脑接收连接")), display, receiveControls,
            Heading(T("连接另一台电脑")), input, viewControls, configure, notice];
        content.RowCount = rows.Length;
        for (var row = 0; row < rows.Length; row++)
        {
            content.RowStyles.Add(new RowStyle(SizeType.AutoSize));
            content.Controls.Add(rows[row], 0, row);
        }

        var viewport = new Panel { Dock = DockStyle.Fill, AutoScroll = true, BackColor = Color.White };
        viewport.Controls.Add(content);
        dialog.Controls.Add(viewport);
        dialog.AutoScaleDimensions = new SizeF(96, 96);
        dialog.AutoScaleMode = AutoScaleMode.Dpi;
        dialog.ResumeLayout(performLayout: true);
        dialog.Load += (_, _) =>
        {
            var bounds = Screen.FromControl(this).WorkingArea;
            dialog.MaximumSize = bounds.Size;
        };
        dialog.ShowDialog(this);
    }
}
