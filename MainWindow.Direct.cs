using System.ComponentModel;
using System.ServiceProcess;
using System.Text.Json;
using static LinkDesk.UiText;

namespace LinkDesk;

internal sealed partial class MainWindow
{
    private void ShowDirect()
    {
        using var dialog = new Form
        {
            Text = T("UDP 直连"), StartPosition = FormStartPosition.CenterParent,
            ClientSize = new Size(685, 400), MinimumSize = new Size(520, 350),
            AutoScaleDimensions = new SizeF(96, 96), AutoScaleMode = AutoScaleMode.Dpi,
            Font = Font, BackColor = Canvas
        };
        using var lifetime = new CancellationTokenSource();
        var input = new TextBox
        {
            Dock = DockStyle.Fill, MaxLength = DirectConnection.MaxCodeLength,
            PlaceholderText = "LD6P-O-… / LD6P-A-… / LD4-O-… / LD4-A-…"
        };
        var output = new TextBox { Dock = DockStyle.Fill, ReadOnly = true };
        var notice = Note(T("被控电脑生成 IPv6 或 IPv4 邀请，控制端输入邀请码。"));
        notice.AutoSize = true;
        DirectConnection? session = null;
        string? profile = null;
        var waitingForResponse = false;
        var connected = false;
        var startingHost = false;
        Action refreshButtons = () => { };

        Button DirectAction(string text, Action callback, bool primary = false)
        {
            var button = Action(text, callback, primary);
            button.AutoSize = true;
            button.AutoSizeMode = AutoSizeMode.GrowAndShrink;
            button.MinimumSize = new Size(0, 35);
            button.Padding = new Padding(8, 4, 8, 4);
            return button;
        }

        void Stop()
        {
            var previous = session;
            session = null;
            previous?.Dispose();
            waitingForResponse = false;
            connected = false;
            profile = null;
        }

        var generate6 = DirectAction(T("生成 IPv6 邀请"), async () => await StartAsync(host: true, ipv6: true), primary: true);
        var generate = DirectAction(T("生成 IPv4 邀请"), async () => await StartAsync(host: true));
        var accept = DirectAction(T("连接对方"), async () =>
        {
            if (waitingForResponse && session is { } current)
            {
                waitingForResponse = false;
                refreshButtons();
                await MonitorAsync(current, () => FinishAsync(current, input.Text.Trim()));
            }
            else
            {
                await StartAsync(host: false);
            }
        }, primary: true);
        var stream = DirectAction(T("进入桌面"), () => Execute(() =>
        {
            if (profile is null || presetBox.SelectedItem is not StreamPreset preset) return;
            var target = new RemoteDevice(T("直连设备"), DirectConnection.Address, "Desktop", "", "255.255.255.255");
            var args = RemoteConnections.StreamArguments(target, preset, desktopMouse.Checked);
            DirectConnection.Launch(profile, [.. args.Take(args.Length - 3), "--audio-on-host", .. args.TakeLast(3)]);
        }), primary: true);
        var disconnect = DirectAction(T("断开直连"), () =>
        {
            Stop();
            output.Clear();
            notice.Text = T("UDP 直连已断开。");
            refreshButtons();
        });
        var copy = DirectAction(T("复制连接码"), () => Execute(() => Clipboard.SetText(output.Text)));
        var export = DirectAction(T("保存为文件"), () => Execute(() =>
        {
            using var picker = new SaveFileDialog
            {
                Filter = "LinkDesk (*.ld4;*.ld6p)|*.ld4;*.ld6p",
                FileName = (output.Text.StartsWith("LD4-O-", StringComparison.Ordinal) ||
                    output.Text.StartsWith("LD6P-O-", StringComparison.Ordinal) ? "LinkDesk-Invite" : "LinkDesk-Reply") +
                    (output.Text.StartsWith("LD6P-", StringComparison.Ordinal) ? ".ld6p" : ".ld4")
            };
            if (picker.ShowDialog(dialog) == DialogResult.OK)
                File.WriteAllText(picker.FileName, output.Text);
        }));

        void Execute(Action operation)
        {
            try { operation(); }
            catch (Exception error) when (error is IOException or UnauthorizedAccessException or
                System.Runtime.InteropServices.ExternalException or InvalidOperationException)
            {
                notice.Text = error.Message;
            }
        }

        async Task StartAsync(bool host, bool ipv6 = false)
        {
            if (session is not null || startingHost) return;
            try
            {
                if (host && RemoteConnections.GetHostServiceStatus() != ServiceControllerStatus.Running)
                {
                    startingHost = true;
                    notice.Text = T("正在启动被控服务…");
                    refreshButtons();
                    await RemoteConnections.SetHostServiceRunningAsync(start: true);
                    if (lifetime.IsCancellationRequested) return;
                    RefreshHostStatus();
                }
                session = DirectConnection.Open(host, ipv6);
            }
            catch (Exception error) when (error is IOException or UnauthorizedAccessException or
                System.Runtime.InteropServices.ExternalException or InvalidOperationException or System.ServiceProcess.TimeoutException)
            {
                if (!dialog.IsDisposed) notice.Text = error.Message;
            }
            finally
            {
                startingHost = false;
                if (!dialog.IsDisposed) refreshButtons();
            }
            if (session is not { } current) return;
            output.Clear();
            notice.Text = T("正在获取 UDP 直连地址…");
            refreshButtons();
            await MonitorAsync(current, async () =>
            {
                if (!host) await current.SendAsync(input.Text.Trim());
                var code = await current.WaitForAsync(host ? "offer" : "answer", lifetime.Token);
                if (!ReferenceEquals(current, session)) return;
                output.Text = code;
                if (host)
                {
                    waitingForResponse = true;
                    input.Clear();
                    notice.Text = T("发送邀请码，收到对方的确认码后在下方导入。邀请有效期 5 分钟。");
                    refreshButtons();
                    await Task.Delay(TimeSpan.FromMinutes(5), lifetime.Token);
                    if (ReferenceEquals(current, session) && waitingForResponse)
                        throw new InvalidOperationException(T("邀请已过期，请重新生成。"));
                }
                else
                {
                    notice.Text = T("将确认码发回被控端。被控端导入后将建立 UDP 直连。");
                    refreshButtons();
                    await FinishAsync(current, response: null);
                }
            });
        }

        async Task FinishAsync(DirectConnection current, string? response)
        {
            if (response is not null)
            {
                notice.Text = T("正在建立 UDP 直连…");
                await current.SendAsync(response);
            }
            var path = await current.WaitForAsync("connected", lifetime.Token);
            if (!ReferenceEquals(current, session)) return;
            if (response is null)
            {
                var connectedProfile = await DirectConnection.GetProfileAsync(lifetime.Token);
                if (!ReferenceEquals(current, session)) return;
                profile = connectedProfile;
            }
            output.Clear();
            input.Clear();
            connected = true;
            notice.Text = profile is null
                ? F("UDP 已直连（{0}）。如果对方首次连接，请在本机输入对方显示的 PIN。", path)
                : F("UDP 已直连（{0}）。点「进入桌面」开始。", path);
            refreshButtons();
            await current.WaitForAsync("closed", lifetime.Token);
        }

        async Task MonitorAsync(DirectConnection current, Func<Task> operation)
        {
            try { await operation(); }
            catch (Exception error) when (error is IOException or UnauthorizedAccessException or InvalidOperationException or
                JsonException or OperationCanceledException or HttpRequestException or System.Xml.XmlException)
            {
                if (!ReferenceEquals(current, session) || dialog.IsDisposed) return;
                Stop();
                output.Clear();
                notice.Text = error is HttpRequestException or System.Xml.XmlException or OperationCanceledException
                    ? T("被控服务不可用，请检查服务状态。") : error.Message;
                refreshButtons();
            }
        }

        var import = DirectAction(T("导入文件"), () => Execute(() =>
        {
            using var picker = new OpenFileDialog { Filter = "LinkDesk (*.ld4;*.ld6p)|*.ld4;*.ld6p|Text (*.txt)|*.txt" };
            if (picker.ShowDialog(dialog) != DialogResult.OK) return;
            if (new FileInfo(picker.FileName).Length > DirectConnection.MaxCodeLength + 64)
                throw new InvalidOperationException(T("连接码格式无效，请重新复制完整内容。"));
            input.Text = File.ReadAllText(picker.FileName).Trim();
        }));
        var openPin = DirectAction(T("打开 PIN 页面"), () => Execute(() => Open(RemoteConnections.SunshineWeb + "pin")));
        var content = new TableLayoutPanel
        {
            Dock = DockStyle.Top, AutoSize = true, ColumnCount = 1, Padding = new Padding(16, 12, 16, 12)
        };
        content.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 100));
        var outputTitle = Heading(T("本机生成的连接码"), 16);
        var outputActions = Row(generate6, generate, copy, export);
        var inputTitle = Heading(T("对方发来的连接码"), 16);
        var inputActions = Row(import, accept);
        var sessionActions = Row(openPin, stream, disconnect);
        Control[] codeRows = [outputTitle, output, outputActions, inputTitle, input, inputActions];
        Control[] rows = [notice, .. codeRows, sessionActions];
        refreshButtons = () =>
        {
            foreach (var row in codeRows) row.Visible = !connected;
            generate6.Enabled = generate.Enabled = session is null && !startingHost;
            accept.Text = waitingForResponse ? T("确认连接") : T("连接对方");
            var code = input.Text.TrimStart();
            accept.Enabled = !startingHost && ((session is null && (code.StartsWith("LD4-O-", StringComparison.Ordinal) ||
                code.StartsWith("LD6P-O-", StringComparison.Ordinal))) || (waitingForResponse &&
                code.StartsWith(output.Text.StartsWith("LD6P-O-", StringComparison.Ordinal) ? "LD6P-A-" : "LD4-A-", StringComparison.Ordinal)));
            disconnect.Visible = session is not null;
            openPin.Visible = connected && profile is null;
            stream.Visible = profile is not null;
            copy.Enabled = export.Enabled = output.Text.Length > 0;
        };
        for (var index = 0; index < rows.Length; index++)
        {
            content.RowStyles.Add(new RowStyle(SizeType.AutoSize));
            content.Controls.Add(rows[index], 0, index);
        }
        var viewport = new Panel { Dock = DockStyle.Fill, AutoScroll = true, BackColor = Color.White };
        viewport.Controls.Add(content);
        dialog.Controls.Add(viewport);
        input.TextChanged += (_, _) => refreshButtons();
        dialog.FormClosed += (_, _) => { Stop(); lifetime.Cancel(); };
        refreshButtons();
        dialog.ShowDialog(this);
    }
}

