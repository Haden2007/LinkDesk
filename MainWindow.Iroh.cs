using System.ComponentModel;
using System.Runtime.InteropServices;
using System.ServiceProcess;
using static LinkDesk.UiText;

namespace LinkDesk;

internal sealed partial class MainWindow
{
    private Form? irohInvitation;

    private void ShowIrohInvitation()
    {
        if (ClosingAccess) return;
        if (irohInvitation is { IsDisposed: false } existing)
        {
            existing.Show();
            existing.WindowState = FormWindowState.Normal;
            existing.Activate();
            return;
        }
        if (RemoteConnections.GetHostServiceStatus() != ServiceControllerStatus.Running)
        {
            state.Text = T("请先开启允许被控，再生成 iroh 实验码。");
            return;
        }
        var dialog = new Form
        {
            Text = T("iroh 实验"), Icon = Icon, Font = Font, ShowInTaskbar = false,
            BackColor = Color.White, StartPosition = FormStartPosition.CenterParent,
            ClientSize = new Size(520, 256), FormBorderStyle = FormBorderStyle.FixedDialog,
            MaximizeBox = false, MinimizeBox = false
        };
        dialog.SuspendLayout();
        var status = Note(T("正在准备邀请…"));
        status.ForeColor = Accent;
        var guide = Note(T("将实验码粘贴到另一台 Windows 电脑的「连接其他电脑」。仅用于桌面，10 分钟内可连接一次。"));
        var detail = Note(T("使用 iroh 公共节点协助打洞。实验码包含网络地址，只发给可信设备。关闭本窗口会结束实验连接。"));
        foreach (var label in new[] { status, guide, detail }) label.MaximumSize = new Size(468, 0);
        string? invitation = null;
        DirectConnection? session = null;
        var lifetime = new CancellationTokenSource();
        var token = lifetime.Token;
        var copy = Action(T("复制实验码"), () =>
        {
            if (invitation is null) return;
            Clipboard.SetText(invitation);
            status.Text = T("实验码已复制，请在另一台电脑粘贴。");
        }, primary: true);
        copy.Enabled = false;
        var close = Action(T("结束实验"), dialog.Close);
        var row = Row(copy, close);
        row.Margin = new Padding(0, 10, 0, 0);
        dialog.Controls.Add(Stack(Heading(T("iroh 临时邀请"), 16), guide, detail, status, row));
        dialog.AutoScaleDimensions = new SizeF(96, 96);
        dialog.AutoScaleMode = AutoScaleMode.Dpi;
        dialog.ResumeLayout(true);
        dialog.Disposed += (_, _) =>
        {
            invitation = null;
            lifetime.Cancel();
            session?.Dispose();
            session = null;
            lifetime.Dispose();
            irohInvitation = null;
        };
        dialog.Shown += async (_, _) =>
        {
            try
            {
                if (token.IsCancellationRequested) return;
                session = DirectConnection.Open(host: true, useIroh: true);
                while (!token.IsCancellationRequested)
                {
                    var (kind, value) = await session.ReadAsync(token);
                    if (token.IsCancellationRequested) return;
                    switch (kind)
                    {
                        case "offer" when DirectConnection.IsIrohCode(value):
                            invitation = value;
                            status.Text = T("实验码已就绪，等待连接。");
                            copy.Enabled = true;
                            break;
                        case "localOnly":
                            status.Text = T("公共节点暂不可用，实验码仅包含直连地址。");
                            break;
                        case "connected":
                            invitation = null;
                            copy.Enabled = false;
                            status.Text = T("iroh 已直连，正在接受远程控制。");
                            break;
                    }
                }
            }
            catch (OperationCanceledException) when (token.IsCancellationRequested) { }
            catch (Exception error) when (error is IOException or UnauthorizedAccessException or
                InvalidOperationException or Win32Exception or ExternalException or System.Text.Json.JsonException)
            {
                if (!token.IsCancellationRequested) status.Text = error.Message;
            }
            finally
            {
                invitation = null;
                if (!token.IsCancellationRequested) copy.Enabled = false;
                session?.Dispose();
                session = null;
            }
        };
        irohInvitation = dialog;
        ReceivingControl();
        dialog.Show(this);
    }
}
