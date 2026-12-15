using System.ComponentModel;
using System.Runtime.InteropServices;
using System.ServiceProcess;
using System.Text;
using System.Text.Json;
using static LinkDesk.UiText;

namespace LinkDesk;

internal sealed partial class MainWindow
{
    private Form? directDialog;
    private Form? directReceiveDialog;
    private Func<Task>? restoreDirectReceiver;
    private Action<RemoteDevice>? reconnectDevice;
    private Action<string>? connectByCode;
    private Guid? activeDirectId;

    private void SetActiveComputer(Guid? id)
    {
        var previous = activeDirectId;
        activeDirectId = id;
        if (IsDisposed || Disposing) return;
        foreach (var (device, label) in directoryStatus)
        {
            if (device.DirectId is not Guid key || (key != previous && key != id)) continue;
            label.Text = DeviceStatus(device);
            if (device == Selected) selectedAddress.Text = label.Text;
        }
    }

    private static bool IsDesktopInvitation(string code) =>
        DirectConnection.IsSignaledCode(code) || code.StartsWith("LD4-O-", StringComparison.Ordinal) ||
        code.StartsWith("LD6P-O-", StringComparison.Ordinal);

    private void RestoreSavedDirectReceiver()
    {
        if (DirectConnection.HasSavedInvitation) ShowDirect(incoming: true, restore: true);
    }

    private void ShowDirect(bool incoming = false, bool restore = false, RemoteDevice? saved = null, string? invitation = null)
    {
        if ((incoming ? directReceiveDialog : directDialog) is { IsDisposed: false } existing)
        {
            if (restore)
            {
                if (restoreDirectReceiver is { } resume) _ = resume();
                return;
            }
            if (!existing.Visible) existing.Show();
            if (existing.WindowState == FormWindowState.Minimized) existing.WindowState = FormWindowState.Normal;
            existing.Activate();
            if (saved is not null) reconnectDevice?.Invoke(saved);
            if (invitation is not null) connectByCode?.Invoke(invitation);
            return;
        }
        var dialog = new Form
        {
            Text = T(incoming ? "接收直连" : "连接另一台电脑"), StartPosition = FormStartPosition.Manual,
            ClientSize = new Size(685, 400), MinimumSize = new Size(520, 350),
            AutoScaleDimensions = new SizeF(96, 96), AutoScaleMode = AutoScaleMode.Dpi,
            Font = Font, BackColor = Canvas, ShowInTaskbar = false, KeyPreview = !incoming
        };
        var lifetime = new CancellationTokenSource();
        var lifetimeToken = lifetime.Token;
        var input = new TextBox
        {
            Dock = DockStyle.Fill, MaxLength = DirectConnection.MaxCodeLength,
            PlaceholderText = "LD-F-… / LD-R-… / LD-D-… / LD6P-O-… / LD4-O-…"
        };
        var output = new TextBox { Dock = DockStyle.Fill, ReadOnly = true };
        var notice = Note(T(incoming ? "生成邀请并发送给控制端。" : "输入被控电脑发来的邀请码。"));
        notice.Dock = DockStyle.Fill;
        notice.MaximumSize = Size.Empty;
        var invitationReadyText = T("单码邀请已开启。可在后台接收已配对设备的重连。");
        var retryCoordinatorText = T("正在重试共享信令和直连网络。");
        var retryAddressText = T("正在等待已保存的地址和邀请端口恢复。");
        if (incoming)
        {
            // Reserve room for each receiver status at the current DPI and window width.
            string[] statusMessages = [invitationReadyText, retryCoordinatorText, retryAddressText,
                F("UDP 已直连（{0}）。单码邀请会自动完成首次配对。", "IPv6 srflx/srflx")];
            int measuredWidth = 0;
            Font? measuredFont = null;
            void ReserveStatusHeight(object? sender, EventArgs args)
            {
                var width = notice.ClientSize.Width;
                if (width <= 0 || (width == measuredWidth && notice.Font.Equals(measuredFont))) return;
                measuredWidth = width;
                measuredFont = notice.Font;
                using var measure = new Label { AutoSize = true, Font = notice.Font, UseCompatibleTextRendering = notice.UseCompatibleTextRendering };
                int height = 0;
                foreach (var message in statusMessages)
                {
                    measure.Text = message;
                    height = Math.Max(height, measure.GetPreferredSize(new Size(width, 0)).Height);
                }
                notice.MinimumSize = new Size(0, height);
            }
            notice.SizeChanged += ReserveStatusHeight;
            notice.FontChanged += ReserveStatusHeight;
        }
        DirectConnection? session = null;
        string? profile = null;
        Guid? peerId = null;
        string peerName = "";
        string fixedCode = "";
        RemoteDevice? requested = null;
        bool openDesktopAfterConnect = false;
        var waitingForResponse = false;
        var singleCode = false;
        var connected = false;
        var startingHost = false;
        var receivingInBackground = false;
        var keepInvitation = new CheckBox
        {
            AutoSize = true,
            Checked = DirectConnection.KeepLocalInvitationByDefault,
            Text = T("下次打开 LinkDesk 时恢复固定设备邀请")
        };
        var savingInvitation = false;
        string? sharedFile = null;
        string? sharedFolder = null;
        string? uploadDestination = null;
        string? folderReceiveDirectory = null;
        var folderReceivePending = false;
        var fileQueues = new Dictionary<string, DirectTransferQueue>(StringComparer.Ordinal);
        DirectTransferQueue? fileQueue = null;
        string? connectingQueueKey = null;
        var fileProgress = new ProgressBar { Dock = DockStyle.Fill, Height = 14, Maximum = 100 };
        var fileQueueView = new ListView
        {
            AccessibleName = T("文件传输队列"), Dock = DockStyle.Fill, Height = 122, View = View.Details,
            FullRowSelect = true, MultiSelect = false, HideSelection = false, ShowItemToolTips = true,
            HeaderStyle = ColumnHeaderStyle.Nonclickable
        };
        var taskColumn = fileQueueView.Columns.Add(T("传输任务"), 390);
        var statusColumn = fileQueueView.Columns.Add(T("传输状态"), 150);
        void FitFileQueueColumns()
        {
            if (!fileQueueView.IsHandleCreated || !fileQueueView.Visible) return;
            string[] statusLabels = [statusColumn.Text, F("传输中 {0}%", 100), T("等待重连")];
            int statusWidth = statusLabels.Max(label => TextRenderer.MeasureText(label, fileQueueView.Font).Width)
                + fileQueueView.LogicalToDeviceUnits(20);
            int taskWidth = Math.Max(fileQueueView.LogicalToDeviceUnits(120),
                fileQueueView.ClientSize.Width - statusWidth - SystemInformation.VerticalScrollBarWidth);
            if (statusColumn.Width != statusWidth) statusColumn.Width = statusWidth;
            if (taskColumn.Width != taskWidth) taskColumn.Width = taskWidth;
        }
        fileQueueView.SizeChanged += (_, _) => FitFileQueueColumns();
        fileQueueView.VisibleChanged += (_, _) => FitFileQueueColumns();
        fileQueueView.FontChanged += (_, _) => FitFileQueueColumns();
        fileQueueView.HandleCreated += (_, _) => FitFileQueueColumns();
        var receivingFiles = false;
        string? clipboardSession = null;
        var clipboardShared = false;
        var clipboardPending = false;
        var clipboardReceiveAllowed = false;
        string? receivedClipboardText = null;
        var shareCaption = Note("");
        var uploadCaption = Note("");
        Action refreshButtons = () => { };
        Action refreshFileQueue = () => { };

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
            singleCode = false;
            connected = false;
            profile = null;
            peerId = null;
            if (!incoming) SetActiveComputer(null);
            openDesktopAfterConnect = false;
            fixedCode = "";
            requested = null;
            receivingInBackground = false;
            fileQueue?.Interrupt();
            connectingQueueKey = null;
            sharedFolder = null;
            folderReceiveDirectory = null;
            folderReceivePending = false;
            receivingFiles = false;
            ResetClipboard();
        }

        void ResetClipboard()
        {
            clipboardSession = null;
            clipboardShared = false;
            clipboardPending = false;
            clipboardReceiveAllowed = false;
            receivedClipboardText = null;
        }

        var local6 = DirectAction(T("生成 IPv6 单码邀请"),
            async () => await StartAsync(host: true, ipv6: true, localInvite: true), primary: true);
        var local4 = DirectAction(T("IPv4 固定设备邀请"),
            async () => await StartAsync(host: true, localInvite: true));
        var generate6 = DirectAction(T("生成 IPv6 邀请"), async () => await StartAsync(host: true, ipv6: true));
        var generate = DirectAction(T("生成 IPv4 邀请"), async () => await StartAsync(host: true));
        Task RestoreInvitationAsync() => DirectConnection.HasSavedInvitation
            ? StartAsync(host: true, ipv6: true, localInvite: true, resumeSaved: true)
            : Task.CompletedTask;
        var resumeInvitation = DirectAction(T("恢复已保存的邀请"), async () => await RestoreInvitationAsync(), primary: true);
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
        void StartDesktop()
        {
            if (profile is null || presetBox.SelectedItem is not StreamPreset preset) return;
            var target = new RemoteDevice(T("直连设备"), DirectConnection.Address, "Desktop", "", "255.255.255.255");
            var args = RemoteConnections.StreamArguments(target, preset, desktopMouse.Checked, playAudioOnHost.Checked);
            DirectConnection.Launch(profile, singleCode, args);
            if (fixedCode.Length > 0 && peerId is Guid id && requested is null && storageAvailable)
                RememberDirectDevice(id, peerName, fixedCode);
        }
        var stream = DirectAction(T("进入桌面"), () => Execute(StartDesktop), primary: true);
        var disconnect = DirectAction(T("断开直连"), () => Execute(() =>
        {
            if (incoming && (receivingInBackground || session is null))
            {
                File.Delete(DirectConnection.LocalInvitationProfile);
                DirectConnection.SaveLocalInvitationPreference(false);
                keepInvitation.Checked = false;
            }
            Stop();
            output.Clear();
            notice.Text = T("UDP 直连已断开。");
            refreshButtons();
        }));
        var hideInvitation = DirectAction(T("后台接收"), dialog.Hide);
        var chooseSharedFile = DirectAction(T("选择共享文件"), () => Execute(() =>
        {
            if (sharedFile is not null)
            {
                sharedFile = null;
            }
            else
            {
                using var picker = new OpenFileDialog { CheckFileExists = true };
                if (picker.ShowDialog(dialog) != DialogResult.OK) return;
                sharedFile = picker.FileName;
            }
            refreshButtons();
        }));
        var chooseSharedFolder = DirectAction(T("选择共享文件夹"), async () =>
        {
            if (session is not { } current || (!receivingInBackground && !connected)) return;
            string? directory = null;
            if (sharedFolder is null)
            {
                using var picker = new FolderBrowserDialog { ShowNewFolderButton = false };
                if (picker.ShowDialog(dialog) != DialogResult.OK || !ReferenceEquals(session, current)) return;
                directory = picker.SelectedPath;
            }
            var previous = sharedFolder;
            sharedFolder = directory;
            refreshButtons();
            try
            {
                await current.SendAsync("share-folder " + JsonSerializer.Serialize(directory ?? ""));
            }
            catch (Exception error) when (error is IOException or InvalidOperationException)
            {
                if (!ReferenceEquals(session, current)) return;
                sharedFolder = previous;
                refreshButtons();
                notice.Text = T("无法更新共享文件夹。");
            }
        });
        var chooseUploadDestination = DirectAction(T("允许接收文件"), () => Execute(() =>
        {
            if (uploadDestination is not null)
            {
                uploadDestination = null;
            }
            else
            {
                using var picker = new SaveFileDialog { FileName = "LinkDesk-upload", OverwritePrompt = false };
                if (picker.ShowDialog(dialog) != DialogResult.OK) return;
                if (File.Exists(picker.FileName))
                {
                    notice.Text = T("目标文件已存在，请选择新文件名。");
                    return;
                }
                uploadDestination = picker.FileName;
            }
            refreshButtons();
        }));
        var chooseFolderDestination = DirectAction(T("允许接收文件夹"), async () =>
        {
            if (session is not { } current || folderReceivePending || (!receivingInBackground && !connected)) return;
            var destination = "";
            if (folderReceiveDirectory is null)
            {
                using var picker = new FolderBrowserDialog { Description = T("选择收到的文件夹存放位置") };
                if (picker.ShowDialog(dialog) != DialogResult.OK || !ReferenceEquals(session, current)) return;
                destination = picker.SelectedPath;
            }
            folderReceivePending = true;
            refreshButtons();
            try
            {
                await current.SendAsync("receive-folder " + JsonSerializer.Serialize(destination));
            }
            catch (Exception error) when (error is IOException or InvalidOperationException)
            {
                if (!ReferenceEquals(session, current)) return;
                folderReceivePending = false;
                refreshButtons();
                notice.Text = T("无法更新文件夹接收授权。");
            }
        });
        async Task RunNextFileTransferAsync(DirectConnection current)
        {
            if (!ReferenceEquals(current, session) || !receivingFiles ||
                fileQueue?.StartNext() is not { } job) return;
            fileProgress.Style = ProgressBarStyle.Blocks;
            fileProgress.Value = 0;
            notice.Text = job.Kind switch
            {
                DirectTransferKind.UploadFile => T("正在上传文件…"),
                DirectTransferKind.UploadFiles => T("正在整理并上传所选文件…"),
                DirectTransferKind.DownloadFile => T("正在下载并校验文件…"),
                DirectTransferKind.UploadFolder => T("正在整理并上传文件夹…"),
                _ => T("正在下载并校验文件夹…")
            };
            refreshButtons();
            await MonitorAsync(current, () => current.SendAsync(job.Command));
        }
        async Task QueueFileTransferAsync(DirectConnection current, DirectTransferQueue.Job job, string tooLong)
        {
            if (!ReferenceEquals(current, session) || !receivingFiles || fileQueue is not { } queue) return;
            if (Encoding.UTF8.GetByteCount(job.Command) > DirectConnection.MaxCodeLength)
            {
                notice.Text = T(tooLong);
                return;
            }
            if (!queue.Enqueue(job))
            {
                notice.Text = T("此任务已在传输队列中。");
                return;
            }
            refreshButtons();
            await RunNextFileTransferAsync(current);
        }
        async Task QueueUploadSelectionAsync(DirectConnection current, IEnumerable<string> paths)
        {
            if (!ReferenceEquals(current, session) || !receivingFiles) return;
            var selected = paths.Distinct(StringComparer.OrdinalIgnoreCase).Order(StringComparer.OrdinalIgnoreCase).ToArray();
            if (selected.Length == 0 || selected.Any(path => !Path.IsPathFullyQualified(path)))
            {
                notice.Text = T("请选择资源管理器中的文件或文件夹。");
                return;
            }
            if (selected.Length == 1)
            {
                var kind = Directory.Exists(selected[0]) ? DirectTransferKind.UploadFolder : DirectTransferKind.UploadFile;
                await QueueFileTransferAsync(current, new(kind, selected[0]), "文件路径过长，请选择其他文件。");
                return;
            }
            var name = $"LinkDesk-{DateTime.Now:yyyyMMdd-HHmmss}-{Guid.NewGuid().ToString("N")[..8]}";
            await QueueFileTransferAsync(current, new(DirectTransferKind.UploadFiles, name, selected),
                "所选文件的路径总长度过长，请分批选择。");
        }

        async Task PasteFilesAsync()
        {
            if (session is not { } current || !receivingFiles) return;
            string[] paths;
            try
            {
                paths = Clipboard.GetFileDropList().Cast<string>().ToArray();
            }
            catch (ExternalException)
            {
                notice.Text = T("剪贴板暂时无法读取，请稍后重试。");
                return;
            }
            if (paths.Length == 0)
            {
                notice.Text = T("请先在资源管理器中复制文件或文件夹。");
                return;
            }
            await QueueUploadSelectionAsync(current, paths);
        }

        var pasteFiles = DirectAction(T("粘贴文件"), async () => await PasteFilesAsync());
        dialog.KeyDown += async (_, key) =>
        {
            if (!receivingFiles || key.KeyData != (Keys.Control | Keys.V)) return;
            key.SuppressKeyPress = true;
            await PasteFilesAsync();
        };
        var uploadFile = DirectAction(T("上传文件"), async () =>
        {
            if (session is not { } current || !receivingFiles) return;
            using var picker = new OpenFileDialog { CheckFileExists = true, Multiselect = true };
            if (picker.ShowDialog(dialog) != DialogResult.OK) return;
            await QueueUploadSelectionAsync(current, picker.FileNames);
        });
        var receiveFile = DirectAction(T("下载共享文件"), async () =>
        {
            if (session is not { } current || !receivingFiles) return;
            using var picker = new SaveFileDialog { FileName = "LinkDesk-download", OverwritePrompt = false };
            if (picker.ShowDialog(dialog) != DialogResult.OK || !ReferenceEquals(current, session)) return;
            if (File.Exists(picker.FileName))
            {
                notice.Text = T("目标文件已存在，请选择新文件名。");
                return;
            }
            await QueueFileTransferAsync(current, new(DirectTransferKind.DownloadFile, picker.FileName),
                "目标路径过长，请选择其他位置。");
        });
        async Task PickFolderTransferAsync(bool upload)
        {
            if (session is not { } current || !receivingFiles) return;
            using var picker = new FolderBrowserDialog
            {
                Description = T(upload ? "选择要上传的文件夹" : "选择下载文件夹的存放位置"),
                ShowNewFolderButton = !upload
            };
            if (picker.ShowDialog(dialog) != DialogResult.OK) return;
            await QueueFileTransferAsync(current, new(upload ? DirectTransferKind.UploadFolder : DirectTransferKind.DownloadFolder,
                picker.SelectedPath), "文件夹路径过长，请选择其他位置。");
        }
        var uploadFolder = DirectAction(T("上传文件夹"), async () => await PickFolderTransferAsync(upload: true));
        var downloadFolder = DirectAction(T("下载共享文件夹"), async () => await PickFolderTransferAsync(upload: false));
        var cancelFile = DirectAction(T("取消传输"), async () =>
        {
            if (session is not { } current || fileQueue?.BeginCancellation() != true) return;
            notice.Text = T("正在取消文件传输…");
            refreshButtons();
            await MonitorAsync(current, () => current.SendAsync("{\"Cancel\":true}"));
        });
        DirectTransferQueue.Job? SelectedFileJob() => fileQueueView.SelectedItems.Count == 1 ?
            fileQueueView.SelectedItems[0].Tag as DirectTransferQueue.Job : null;
        var toggleFileQueue = DirectAction(T("暂停队列"), async () =>
        {
            if (fileQueue is not { } queue) return;
            queue.Paused = !queue.Paused;
            refreshButtons();
            if (!queue.Paused && session is { } current) await RunNextFileTransferAsync(current);
        });
        var cancelWaitingFile = DirectAction(T("取消所选待传任务"), () =>
        {
            if (SelectedFileJob() is { } job && fileQueue?.CancelWaiting(job) == true) refreshButtons();
        });
        var retryFile = DirectAction(T("重试所选任务"), async () =>
        {
            if (SelectedFileJob() is not { } job || fileQueue?.Retry(job) != true) return;
            refreshButtons();
            if (session is { } current) await RunNextFileTransferAsync(current);
        });
        var copy = DirectAction(T("复制连接码"), () => Execute(() => Clipboard.SetText(output.Text)));
        async Task UpdateClipboardAsync(bool clear)
        {
            if (!connected || clipboardPending || clipboardSession is not { } generation || session is not { } current)
                return;
            try
            {
                string value = clear ? "" : Clipboard.GetText();
                if (!clear && value.Length == 0)
                {
                    notice.Text = T("本机剪贴板没有可共享的文字。");
                    return;
                }
                if (Encoding.UTF8.GetByteCount(value) > DirectConnection.MaxClipboardBytes)
                {
                    notice.Text = T("剪贴板文字超过 16 KB。");
                    return;
                }
                clipboardPending = true;
                refreshButtons();
                await current.SendClipboardAsync(generation, Encoding.UTF8.GetBytes(value));
            }
            catch (Exception error) when (error is IOException or InvalidOperationException or
                System.Runtime.InteropServices.ExternalException)
            {
                if (!ReferenceEquals(current, session) || dialog.IsDisposed) return;
                clipboardPending = false;
                notice.Text = T("无法共享剪贴板文字。");
                refreshButtons();
            }
        }
        var shareClipboard = DirectAction(T("共享剪贴板文字"), async () => await UpdateClipboardAsync(false));
        var clearClipboard = DirectAction(T("清除共享文字"), async () => await UpdateClipboardAsync(true));

        async Task ToggleClipboardReceiveAsync()
        {
            if (!connected || clipboardPending || clipboardSession is not { } generation || session is not { } current)
                return;
            clipboardPending = true;
            refreshButtons();
            try
            {
                await current.AllowClipboardReceiveAsync(generation, !clipboardReceiveAllowed);
            }
            catch (Exception error) when (error is IOException or InvalidOperationException)
            {
                if (!ReferenceEquals(current, session) || dialog.IsDisposed) return;
                clipboardPending = false;
                notice.Text = T("无法更新剪贴板接收权限。");
                refreshButtons();
            }
        }
        var allowClipboardReceive = DirectAction(T("允许接收一段文字"), async () => await ToggleClipboardReceiveAsync());
        var copyReceivedClipboard = DirectAction(T("复制收到的文字"), () => Execute(() =>
        {
            if (!connected || receivedClipboardText is not { } text) return;
            Clipboard.SetText(text);
            receivedClipboardText = null;
            notice.Text = T("收到的文字已复制到本机剪贴板。");
            refreshButtons();
        }));

        bool UpdateClipboardStatus(string status, string value)
        {
            switch (status)
            {
                case "clipboardSession":
                    clipboardSession = value;
                    break;
                case "clipboardUpdated" when clipboardSession is { } generation &&
                    value.StartsWith(generation + ":", StringComparison.Ordinal):
                    clipboardPending = false;
                    clipboardShared = value.EndsWith(":shared", StringComparison.Ordinal);
                    notice.Text = T(clipboardShared ? "文字已共享给当前直连设备。" : "共享文字已清除。");
                    break;
                case "clipboardRejected":
                    clipboardPending = false;
                    notice.Text = T("无法共享剪贴板文字，请检查当前直连。");
                    break;
                case "clipboardReceiveChanged" when clipboardSession is { } receiveGeneration &&
                    value.StartsWith(receiveGeneration + ":", StringComparison.Ordinal):
                    clipboardPending = false;
                    clipboardReceiveAllowed = value.EndsWith(":allow", StringComparison.Ordinal);
                    notice.Text = T(clipboardReceiveAllowed ? "当前设备可发送一段剪贴板文字。" : "已取消接收剪贴板文字。");
                    break;
                case "clipboardReceiveRejected" when value == clipboardSession:
                    clipboardPending = false;
                    notice.Text = T("无法更新剪贴板接收权限。");
                    break;
                case "clipboardReceived" when clipboardReceiveAllowed && clipboardSession is { } receivedGeneration &&
                    value.StartsWith(receivedGeneration + ":", StringComparison.Ordinal):
                    byte[] received = Convert.FromBase64String(value[(receivedGeneration.Length + 1)..]);
                    clipboardReceiveAllowed = false;
                    if (received.Length is > 0 and <= DirectConnection.MaxClipboardBytes)
                    {
                        receivedClipboardText = Encoding.UTF8.GetString(received);
                        notice.Text = T("已收到设备共享的文字。");
                    }
                    break;
                default:
                    return false;
            }
            refreshButtons();
            return true;
        }
        var export = DirectAction(T("保存为文件"), () => Execute(() =>
        {
            using var picker = new SaveFileDialog
            {
                Filter = "LinkDesk (*.ld4;*.ld6p)|*.ld4;*.ld6p",
                FileName = (DirectConnection.IsSignaledCode(output.Text) || output.Text.StartsWith("LD4-O-", StringComparison.Ordinal) ||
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

        void UpdateInvitation(string status, string value)
        {
            var wasReceiving = receivingInBackground;
            var codeChanged = false;
            switch (status)
            {
                case "offer":
                    ResetClipboard();
                    connected = false;
                    receivingInBackground = true;
                    codeChanged = output.Text != value;
                    if (codeChanged) output.Text = value;
                    notice.Text = invitationReadyText;
                    break;
                case "connected":
                    ResetClipboard();
                    connected = true;
                    receivingInBackground = true;
                    notice.Text = F("UDP 已直连（{0}）。单码邀请会自动完成首次配对。", value);
                    break;
                case "waitingNetwork":
                    ResetClipboard();
                    connected = false;
                    receivingInBackground = true;
                    notice.Text = value == "coordinator" ? retryCoordinatorText : retryAddressText;
                    break;
                case "fileReceived":
                    notice.Text = T("文件已接收并通过校验。");
                    break;
                default:
                    if (UpdateFolderStatus(status, value)) return;
                    UpdateClipboardStatus(status, value);
                    break;
            }
            if (wasReceiving != receivingInBackground || codeChanged) refreshButtons();
        }

        bool UpdateFolderStatus(string state, string value)
        {
            switch (state)
            {
                case "folderPreparing":
                    notice.Text = T("正在准备共享文件夹…");
                    break;
                case "folderReady":
                    notice.Text = T("共享文件夹已准备好。");
                    break;
                case "folderRejected":
                    sharedFolder = null;
                    notice.Text = T("无法准备共享文件夹，请检查读取权限、目录内容和可用空间。");
                    refreshButtons();
                    break;
                case "folderCleared":
                    notice.Text = T("已停止共享文件夹。");
                    break;
                case "folderReceiveReady":
                    folderReceivePending = false;
                    folderReceiveDirectory = value;
                    notice.Text = T("已允许接收一个文件夹。");
                    refreshButtons();
                    break;
                case "folderReceiveCleared":
                case "folderReceiveRejected":
                case "folderReceived":
                    folderReceivePending = false;
                    folderReceiveDirectory = null;
                    notice.Text = state switch
                    {
                        "folderReceived" => F("已接收并校验文件夹：{0}", value),
                        "folderReceiveRejected" => T("无法使用所选文件夹接收文件。"),
                        _ => T("已取消文件夹接收授权。")
                    };
                    refreshButtons();
                    break;
                case "folderUploadResumed":
                    notice.Text = T("正在从断点继续接收文件夹…");
                    break;
                default:
                    return false;
            }
            return true;
        }

        async Task StartAsync(bool host, bool ipv6 = false, bool localInvite = false, bool resumeSaved = false)
        {
            if (session is not null || startingHost) return;
            try
            {
                if (host && RemoteConnections.GetHostServiceStatus() != ServiceControllerStatus.Running)
                {
                    startingHost = true;
                    notice.Text = T("正在启动被控服务…");
                    refreshButtons();
                    await RemoteConnections.EnsureHostServiceRunningAsync();
                    if (lifetimeToken.IsCancellationRequested) return;
                    RefreshHostStatus();
                }
                if (resumeSaved && !DirectConnection.HasSavedInvitation) return;
                savingInvitation = localInvite && keepInvitation.Checked;
                if (localInvite && !resumeSaved) DirectConnection.SaveLocalInvitationPreference(keepInvitation.Checked);
                session = DirectConnection.Open(host, ipv6, localInvite, sharedFile, uploadDestination, savingInvitation);
            }
            catch (Exception error) when (error is IOException or UnauthorizedAccessException or
                System.Runtime.InteropServices.ExternalException or InvalidOperationException or System.ServiceProcess.TimeoutException)
            {
                requested = null;
                openDesktopAfterConnect = false;
                if (!dialog.IsDisposed)
                {
                    notice.Text = error is Win32Exception { NativeErrorCode: 1223 }
                        ? T("Windows 已取消启动被控服务。允许后可恢复已保存的邀请。")
                        : error.Message;
                    if (resumeSaved && !dialog.Visible) dialog.Show();
                }
            }
            finally
            {
                startingHost = false;
                if (!dialog.IsDisposed) refreshButtons();
            }
            if (session is not { } current) return;
            singleCode = localInvite;
            output.Clear();
            notice.Text = T("正在获取 UDP 直连地址…");
            refreshButtons();
            await MonitorAsync(current, async () =>
            {
                if (localInvite)
                {
                    (string State, string Value)? lastNotification = null;
                    while (ReferenceEquals(current, session))
                    {
                        var notification = await current.ReadAsync(lifetimeToken);
                        if (!ReferenceEquals(current, session)) return;
                        if (notification == lastNotification &&
                            !notification.State.StartsWith("clipboard", StringComparison.Ordinal)) continue;
                        lastNotification = notification;
                        UpdateInvitation(notification.State, notification.Value);
                    }
                    return;
                }
                if (!host)
                {
                    var codeToSend = input.Text.Trim();
                    fixedCode = DirectConnection.IsFixedCode(codeToSend) ? codeToSend : "";
                    connectingQueueKey = DirectTransferQueue.InvitationKey(codeToSend);
                    await current.SendAsync(codeToSend);
                    if (DirectConnection.IsSignaledCode(codeToSend))
                    {
                        singleCode = true;
                        notice.Text = T("正在自动交换直连参数…");
                        await FinishAsync(current, response: null);
                        return;
                    }
                }
                var code = await current.WaitForAsync(host ? "offer" : "answer", lifetimeToken);
                if (!ReferenceEquals(current, session)) return;
                output.Text = code;
                if (host)
                {
                    if (DirectConnection.IsSignaledCode(code))
                    {
                        singleCode = true;
                        notice.Text = T("请把这个连接码发给控制端。双方会在后台交换直连参数。");
                        refreshButtons();
                        await FinishAsync(current, response: null, controlling: false);
                        return;
                    }
                    waitingForResponse = true;
                    input.Clear();
                    notice.Text = T("发送邀请码，收到对方的确认码后在下方导入。邀请有效期 5 分钟。");
                    refreshButtons();
                    await Task.Delay(TimeSpan.FromMinutes(5), lifetimeToken);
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

        async Task FinishAsync(DirectConnection current, string? response, bool controlling = true)
        {
            if (response is not null)
            {
                notice.Text = T("正在建立 UDP 直连…");
                await current.SendAsync(response);
            }
            var path = await current.WaitForAsync("connected", lifetimeToken);
            if (!ReferenceEquals(current, session)) return;
            if (response is null && controlling)
            {
                (string Directory, Guid Id, string Name)? hostInfo = null;
                try { hostInfo = await DirectConnection.GetProfileAsync(lifetimeToken); }
                catch (Exception error) when (error is HttpRequestException or System.Xml.XmlException or
                    InvalidOperationException or TaskCanceledException)
                {
                    // File transfer only requires the authenticated tunnel.
                }
                if (!ReferenceEquals(current, session)) return;
                if (requested is not null && hostInfo?.Id != requested.DirectId)
                    throw new InvalidOperationException(T("未能确认已保存电脑的身份，请检查被控服务和邀请。"));
                profile = hostInfo?.Directory;
                peerName = hostInfo?.Name ?? "";
                peerId = hostInfo?.Id;
                SetActiveComputer(peerId);
                if (connectingQueueKey is { } key)
                {
                    if (!fileQueues.TryGetValue(key, out fileQueue))
                    {
                        fileQueue = new DirectTransferQueue();
                        fileQueues.Add(key, fileQueue);
                    }
                }
                receivingFiles = true;
            }
            output.Clear();
            input.Clear();
            connected = true;
            notice.Text = profile is not null ? F("UDP 已直连（{0}）。点「进入桌面」开始。", path)
                : receivingFiles ? F("UDP 已直连（{0}）。可以下载共享文件。", path)
                : F(singleCode ? "UDP 已直连（{0}）。单码邀请会自动完成首次配对。"
                    : "UDP 已直连（{0}）。如果对方首次连接，请在本机输入对方显示的 PIN。", path);
            refreshButtons();
            if ((requested is not null || openDesktopAfterConnect) && profile is not null) Execute(StartDesktop);
            openDesktopAfterConnect = false;
            await RunNextFileTransferAsync(current);
            while (ReferenceEquals(current, session))
            {
                var (state, value) = await current.ReadAsync(lifetimeToken);
                if (!ReferenceEquals(current, session)) return;
                if (state == "closed") throw new InvalidOperationException(T("UDP 直连已断开。"));
                if (UpdateFolderStatus(state, value)) continue;
                if (UpdateClipboardStatus(state, value)) continue;
                if (state == "fileReceived")
                {
                    notice.Text = T("文件已接收并通过校验。");
                    continue;
                }
                if (state == "fileUploadResumed")
                {
                    notice.Text = T("正在从断点继续接收文件…");
                    continue;
                }
                if (fileQueue is not { Active: { } job } queue) continue;
                if (state == "folderTransferPreparing")
                {
                    fileProgress.Style = ProgressBarStyle.Marquee;
                    continue;
                }
                if (state == "fileProgress" && int.TryParse(value, out var percent))
                {
                    if (fileProgress.Style == ProgressBarStyle.Marquee) fileProgress.Style = ProgressBarStyle.Blocks;
                    job.Progress = fileProgress.Value = Math.Clamp(percent, 0, 100);
                    refreshFileQueue();
                    continue;
                }
                if (state == "fileVerifying")
                {
                    job.State = DirectTransferState.Verifying;
                    notice.Text = T("正在完成文件校验…");
                    refreshButtons();
                    continue;
                }
                if (state is not ("fileComplete" or "fileError" or "fileUploaded" or "fileCancelled" or
                    "folderComplete" or "folderUploaded")) continue;
                var message = state switch
                {
                    "fileComplete" => T("文件校验通过，下载完成。"),
                    "folderComplete" => F("已校验并保存文件夹：{0}", value),
                    "fileUploaded" => T("文件已上传，对方已确认校验通过。"),
                    "folderUploaded" when job.Kind == DirectTransferKind.UploadFiles =>
                        T("所选文件已上传，对方已确认整批文件通过校验。"),
                    "folderUploaded" => T("文件夹已上传，对方已确认校验通过。"),
                    "fileCancelled" => T("文件传输已取消。"),
                    _ => value switch
                    {
                        "fileUnavailable" when job.IsFolder => T("对方没有可下载的共享文件夹。"),
                        "uploadUnavailable" when job.Kind == DirectTransferKind.UploadFiles =>
                            T("批量文件会保存为一个文件夹，请让对方点「允许接收文件夹」。"),
                        "uploadUnavailable" when job.IsFolder => T("对方尚未允许接收文件夹。"),
                        "fileExists" when job.IsFolder => T("已有同名文件夹，请选择其他存放位置。"),
                        "folderSource" when job.Kind == DirectTransferKind.UploadFiles =>
                            T("无法整理所选文件，请检查文件是否同名、可读取，以及磁盘空间是否足够。"),
                        "folderSource" => T("无法读取所选文件夹，请检查目录内容、读取权限和可用空间。"),
                        "folderDestination" => T("无法使用所选位置保存文件夹。"),
                        "folderUnsupported" => T("对方的 LinkDesk 版本尚不支持接收文件夹。"),
                        "fileUnavailable" => T("对方没有可下载的共享文件。"),
                        "uploadUnavailable" => T("对方未允许接收文件。"),
                        "uploadDestinationUsed" => T("对方的接收位置已使用，请让对方重新设置。"),
                        "fileSource" => T("所选文件不可读取，或超过 32 GB。"),
                        "fileExists" => T("目标文件已存在，请选择新文件名。"),
                        "fileIntegrity" => T("文件校验失败，未保存目标文件。"),
                        _ => T("文件传输失败，请检查网络和磁盘空间。")
                    }
                };
                queue.Finish(state switch
                {
                    "fileError" => DirectTransferState.Failed,
                    "fileCancelled" => DirectTransferState.Cancelled,
                    _ => DirectTransferState.Succeeded
                }, message);
                notice.Text = message;
                refreshButtons();
                await RunNextFileTransferAsync(current);
            }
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
        var outputActions = Row(local6, local4, generate6, generate);
        outputActions.WrapContents = true;
        var resumeActions = Row(resumeInvitation);
        var copyActions = Row(copy, export);
        var fileSettings = Row(chooseSharedFile, chooseUploadDestination);
        fileSettings.WrapContents = true;
        var folderHostSettings = Row(chooseSharedFolder, chooseFolderDestination);
        var clipboardActions = Row(shareClipboard, clearClipboard);
        var clipboardReceiveActions = Row(allowClipboardReceive, copyReceivedClipboard);
        var inputTitle = Heading(T("对方发来的连接码"), 16);
        var inputActions = Row(import, accept);
        var sessionActions = Row(openPin, stream, receiveFile, uploadFile, cancelFile, hideInvitation, disconnect);
        var folderActions = Row(downloadFolder, uploadFolder, pasteFiles);
        var fileQueueActions = Row(toggleFileQueue, cancelWaitingFile, retryFile);
        fileQueueActions.WrapContents = true;
        var fileQueueDetail = Note("");
        fileQueueDetail.Dock = DockStyle.Fill;
        fileQueueDetail.MaximumSize = Size.Empty;
        void RefreshFileQueueSelection()
        {
            var selected = SelectedFileJob();
            cancelWaitingFile.Enabled = selected?.State == DirectTransferState.Waiting;
            retryFile.Enabled = selected?.State is DirectTransferState.Failed or DirectTransferState.Cancelled;
            fileQueueDetail.Text = selected?.Message ?? "";
            fileQueueDetail.Visible = fileQueueView.Visible && fileQueueDetail.Text.Length > 0;
        }
        refreshFileQueue = () =>
        {
            var jobs = fileQueue?.Jobs;
            var count = jobs?.Count ?? 0;
            fileQueueView.Visible = !incoming && count > 0;
            fileQueueActions.Visible = !incoming && (receivingFiles || count > 0);
            cancelWaitingFile.Visible = retryFile.Visible = count > 0;
            toggleFileQueue.Enabled = fileQueue is not null;
            toggleFileQueue.Text = T(fileQueue?.Paused == true ? "继续队列" : "暂停队列");
            if (fileQueueView.Items.Count != count || (jobs is not null &&
                jobs.Where((job, index) => !ReferenceEquals(fileQueueView.Items[index].Tag, job)).Any()))
            {
                var selected = SelectedFileJob();
                fileQueueView.BeginUpdate();
                try
                {
                    fileQueueView.Items.Clear();
                    if (jobs is not null)
                    {
                        foreach (var job in jobs)
                        {
                            var action = T(job.Kind switch
                            {
                                DirectTransferKind.UploadFile => "上传文件",
                                DirectTransferKind.UploadFiles => "批量上传文件",
                                DirectTransferKind.DownloadFile => "下载共享文件",
                                DirectTransferKind.UploadFolder => "上传文件夹",
                                _ => "下载共享文件夹"
                            });
                            var name = Path.GetFileName(Path.TrimEndingDirectorySeparator(job.Path));
                            var item = new ListViewItem(new[] { action + " · " + (name.Length == 0 ? job.Path : name), "" }) { Tag = job };
                            fileQueueView.Items.Add(item);
                            if (ReferenceEquals(selected, job)) item.Selected = true;
                        }
                    }
                }
                finally { fileQueueView.EndUpdate(); }
            }
            foreach (ListViewItem item in fileQueueView.Items)
            {
                if (item.Tag is not DirectTransferQueue.Job job) continue;
                var status = job.State switch
                {
                    DirectTransferState.Waiting when !receivingFiles => T("等待重连"),
                    DirectTransferState.Waiting when fileQueue?.Paused == true => T("已暂停"),
                    DirectTransferState.Waiting => T("等待传输"),
                    DirectTransferState.Running => F("传输中 {0}%", job.Progress),
                    DirectTransferState.Verifying => T("正在校验"),
                    DirectTransferState.Cancelling => T("正在取消"),
                    DirectTransferState.Succeeded => T("传输完成"),
                    DirectTransferState.Failed => T("传输失败"),
                    _ => T("已取消")
                };
                if (item.SubItems[1].Text != status) item.SubItems[1].Text = status;
                item.ToolTipText = job.Message.Length == 0 ? job.Path : job.Message;
            }
            RefreshFileQueueSelection();
        };
        fileQueueView.SelectedIndexChanged += (_, _) => RefreshFileQueueSelection();
        Control[] rows = [notice, resumeActions, outputTitle, output, outputActions, keepInvitation, copyActions, fileSettings,
            folderHostSettings, shareCaption, uploadCaption, clipboardActions, clipboardReceiveActions, inputTitle, input, inputActions,
            sessionActions, folderActions, fileProgress, fileQueueActions, fileQueueView, fileQueueDetail];
        refreshButtons = () =>
        {
            bool showHostOptions = incoming && (!connected || receivingInBackground);
            outputActions.Visible = keepInvitation.Visible = fileSettings.Visible = showHostOptions;
            folderHostSettings.Visible = incoming && (connected || receivingInBackground);
            clipboardActions.Visible = clipboardReceiveActions.Visible = incoming && connected && clipboardSession is not null;
            shareClipboard.Enabled = clearClipboard.Enabled = !clipboardPending;
            clearClipboard.Visible = clipboardShared;
            allowClipboardReceive.Text = T(clipboardReceiveAllowed ? "取消接收文字" : "允许接收一段文字");
            allowClipboardReceive.Enabled = !clipboardPending;
            copyReceivedClipboard.Visible = receivedClipboardText is not null;
            outputTitle.Visible = output.Visible = copyActions.Visible = showHostOptions ||
                (!incoming && !connected && output.Text.Length > 0);
            inputTitle.Visible = input.Visible = inputActions.Visible = !connected && (!incoming || waitingForResponse);
            local6.Enabled = local4.Enabled = generate6.Enabled = generate.Enabled = session is null && !startingHost;
            accept.Text = waitingForResponse ? T("确认连接") : T("连接对方");
            var code = input.Text.TrimStart();
            accept.Enabled = !startingHost && ((session is null && IsDesktopInvitation(code)) || (waitingForResponse &&
                code.StartsWith(output.Text.StartsWith("LD6P-O-", StringComparison.Ordinal) ? "LD6P-A-" : "LD4-A-", StringComparison.Ordinal)));
            var invitationSaved = File.Exists(DirectConnection.LocalInvitationProfile);
            resumeActions.Visible = incoming && session is null && DirectConnection.HasSavedInvitation;
            resumeInvitation.Enabled = !startingHost;
            keepInvitation.Enabled = session is null && !startingHost && !invitationSaved;
            disconnect.Visible = session is not null || (incoming && invitationSaved);
            disconnect.Enabled = !startingHost && (!savingInvitation || receivingInBackground || session is null);
            disconnect.Text = session is null && invitationSaved ? T("撤销已保存的邀请") : T("断开直连");
            hideInvitation.Visible = receivingInBackground;
            if (incoming) directReceiveEntry.Text = T(receivingInBackground ? "直连邀请运行中" : invitationSaved ?
                "已保存直连邀请" : "接收直连");
            openPin.Visible = incoming && connected && !singleCode;
            stream.Visible = profile is not null;
            receiveFile.Visible = receivingFiles;
            receiveFile.Enabled = receivingFiles;
            uploadFile.Visible = receivingFiles;
            uploadFile.Enabled = receivingFiles;
            folderActions.Visible = receivingFiles;
            downloadFolder.Enabled = uploadFolder.Enabled = receivingFiles;
            cancelFile.Visible = fileQueue?.Active is not null;
            cancelFile.Enabled = fileQueue?.Active?.State == DirectTransferState.Running;
            fileProgress.Visible = fileQueue?.Active is not null;
            chooseSharedFile.Enabled = chooseUploadDestination.Enabled = session is null && !startingHost;
            chooseSharedFolder.Enabled = session is not null && (receivingInBackground || connected);
            chooseSharedFolder.Text = T(sharedFolder is null ? "选择共享文件夹" : "停止共享文件夹");
            chooseFolderDestination.Enabled = !folderReceivePending && session is not null && (receivingInBackground || connected);
            chooseFolderDestination.Text = T(folderReceiveDirectory is null ? "允许接收文件夹" : "取消接收文件夹");
            chooseSharedFile.Text = T(sharedFile is null ? "选择共享文件" : "清除共享文件");
            shareCaption.Text = sharedFolder is not null ? F("共享文件夹：{0}", new DirectoryInfo(sharedFolder).Name) :
                sharedFile is null ? "" : F("将共享文件：{0}", Path.GetFileName(sharedFile));
            shareCaption.Visible = sharedFile is not null || sharedFolder is not null;
            chooseUploadDestination.Text = T(uploadDestination is null ? "允许接收文件" : "清除文件接收授权");
            uploadCaption.Text = uploadDestination is null ? "" : F("接收文件名：{0}", Path.GetFileName(uploadDestination));
            uploadCaption.Visible = uploadDestination is not null;
            copy.Enabled = export.Enabled = output.Text.Length > 0;
            refreshFileQueue();
        };
        for (var index = 0; index < rows.Length; index++)
        {
            content.RowStyles.Add(new RowStyle(SizeType.AutoSize));
            content.Controls.Add(rows[index], 0, index);
        }
        var viewport = new Panel { Dock = DockStyle.Fill, AutoScroll = true, BackColor = Color.White };
        if (!incoming)
        {
            foreach (Control target in new Control[] { dialog, viewport, content, fileQueueView })
            {
                target.AllowDrop = true;
                target.DragEnter += (_, drop) =>
                {
                    drop.Effect = receivingFiles && drop.Data?.GetDataPresent(DataFormats.FileDrop, autoConvert: false) == true
                        ? drop.AllowedEffect & DragDropEffects.Copy : DragDropEffects.None;
                };
                target.DragDrop += async (_, drop) =>
                {
                    if (session is not { } current || !receivingFiles ||
                        (drop.AllowedEffect & DragDropEffects.Copy) == 0 ||
                        drop.Data?.GetData(DataFormats.FileDrop, autoConvert: false) is not string[] paths) return;
                    await QueueUploadSelectionAsync(current, paths);
                };
            }
        }
        viewport.Controls.Add(content);
        dialog.Controls.Add(viewport);
        input.TextChanged += (_, _) => refreshButtons();
        dialog.FormClosing += (_, args) =>
        {
            if (args.CloseReason != CloseReason.UserClosing || !receivingInBackground) return;
            args.Cancel = true;
            dialog.Hide();
        };
        void ReleaseSession(object? sender, EventArgs args)
        {
            dialog.Disposed -= ReleaseSession;
            if (incoming) { directReceiveDialog = null; restoreDirectReceiver = null; }
            else { directDialog = null; reconnectDevice = null; connectByCode = null; }
            lifetime.Cancel();
            Stop();
            lifetime.Dispose();
            if (incoming && !directReceiveEntry.IsDisposed) directReceiveEntry.Text = T("接收直连");
        }
        dialog.Disposed += ReleaseSession;
        if (incoming)
        {
            directReceiveDialog = dialog;
            restoreDirectReceiver = RestoreInvitationAsync;
        }
        else
        {
            directDialog = dialog;
            connectByCode = async code =>
            {
                if (session is not null)
                {
                    notice.Text = T("直连会话正在使用中。切换电脑前请先断开。");
                    return;
                }
                input.Text = code;
                openDesktopAfterConnect = true;
                await StartAsync(host: false);
            };
            dialog.AcceptButton = accept;
            reconnectDevice = async device =>
            {
                if (session is not null)
                {
                    if (connected && peerId == device.DirectId) Execute(StartDesktop);
                    else notice.Text = T("直连会话正在使用中。切换电脑前请先断开。");
                    return;
                }
                try { input.Text = DirectConnection.ReadInvitation(device); }
                catch (InvalidOperationException error) { notice.Text = error.Message; return; }
                requested = device;
                await StartAsync(host: false);
            };
        }
        refreshButtons();
        var area = Screen.FromControl(this).WorkingArea;
        var size = dialog.Size;
        dialog.Location = new Point(
            Math.Clamp(Left + (Width - size.Width) / 2, area.Left, Math.Max(area.Left, area.Right - size.Width)),
            Math.Clamp(Top + (Height - size.Height) / 2, area.Top, Math.Max(area.Top, area.Bottom - size.Height)));
        dialog.Owner = this;
        if (restore) _ = RestoreInvitationAsync();
        else
        {
            dialog.Show();
            if (saved is not null) reconnectDevice?.Invoke(saved);
            if (invitation is not null) connectByCode?.Invoke(invitation);
        }
    }
}

