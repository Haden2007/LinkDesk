using System.ComponentModel;
using System.Runtime.InteropServices;
using System.ServiceProcess;
using System.Text;
using System.Text.Json;
using static LinkDesk.UiText;

namespace LinkDesk;

internal sealed partial class MainWindow
{
    internal enum InvitationStart { Create, ManualRestore, BackgroundRestore, Retry }

    // A background launch may use the service rights already granted to
    // this account. A retry must not restart a service stopped externally.
    internal static Task StartInvitationService(InvitationStart start, Func<bool, Task> ensureRunning)
    {
        if (start == InvitationStart.Retry)
            throw new InvalidOperationException(T("被控服务不可用，请检查服务状态。"));
        return ensureRunning(start is InvitationStart.Create or InvitationStart.ManualRestore);
    }

    private Form? directDialog;
    private Func<bool>? directClientInUse;
    private Form? directReceiveDialog;
    private Func<Task>? restoreDirectReceiver;
    private Action<RemoteDevice, bool, bool>? reconnectDevice;
    private Action<string, bool, bool>? connectByCode;
    private Guid? activeDirectId;

    // Commands have acknowledgements even when their payload repeats. In
    // particular, cancelling a voice grant sends no event before re-arming.
    internal static bool SuppressDuplicateInvitation((string State, string Value)? previous,
        (string State, string Value) current) => string.IsNullOrWhiteSpace(current.State) || previous == current &&
        !current.State.StartsWith("clipboard", StringComparison.Ordinal) &&
        !current.State.StartsWith("voice", StringComparison.Ordinal);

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

    private void RestoreSavedDirectReceiver()
    {
        if (ClosingAccess || pausedByUser || receiver.RevocationPending) return;
        var settings = DirectConnection.Invitations.Read();
        if (!settings.Available)
        {
            receiver.Failed(new InvitationStore.Unavailable(), false);
            RenderHostStatus();
            return;
        }
        if (sessions.CanRestore(settings.CanRestore, pausedByUser))
            ShowDirect(incoming: true, restore: true);
    }

    private void ShowDirect(bool incoming = false, bool restore = false, RemoteDevice? saved = null,
        string? invitation = null, bool watchOnly = false, bool callOnly = false)
    {
        if (Exiting || (incoming && sessions.Stopping)) return;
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
            if (saved is not null) reconnectDevice?.Invoke(saved, watchOnly, callOnly);
            if (invitation is not null) connectByCode?.Invoke(invitation, watchOnly, callOnly);
            return;
        }
        var dialog = new Form
        {
            Text = T(incoming ? "邀请连接" : "输入连接码"), Icon = Icon, StartPosition = FormStartPosition.Manual,
            ClientSize = new Size(580, incoming ? 334 : 230), MinimumSize = new Size(490, 256),
            Font = Font, BackColor = Canvas, ShowInTaskbar = false, KeyPreview = !incoming
        };
        dialog.SuspendLayout();
        var lifetime = new CancellationTokenSource();
        var lifetimeToken = lifetime.Token;
        var input = new TextBox
        {
            Dock = DockStyle.Fill, MaxLength = DirectConnection.MaxCodeLength,
            PlaceholderText = T("粘贴对方的连接码"), UseSystemPasswordChar = true
        };
        input.Margin = new Padding(0, 6, 0, 16);
        var output = new TextBox
        {
            Dock = DockStyle.Top, ReadOnly = true, TabStop = false, Multiline = true,
            Height = 72, WordWrap = true, ScrollBars = ScrollBars.Vertical
        };
        var revealCode = false;
        output.TextChanged += (_, _) =>
        {
            revealCode = false;
            output.Select(0, 0);
        };
        var notice = Note(T(incoming ? "生成邀请后，只分享给可信设备。" : "粘贴对方的连接码即可连接。"));
        notice.Dock = DockStyle.Top;
        notice.MaximumSize = new Size(dialog.ClientSize.Width - 44, 0);
        notice.UseMnemonic = false;
        notice.Margin = new Padding(0, 0, 0, 14);
        var invitationPublishedText = T("邀请已生成，请只分享给可信设备。");
        var retryCoordinatorText = T("正在重新连接邀请服务…");
        var retryAddressText = T("正在等待网络恢复…");
        bool toolsOpen = false;
        VoiceControls? voice = null;
        DirectConnection? session = null;
        string? profile = null;
        Guid? peerId = null;
        string peerName = "";
        string fixedCode = "";
        RemoteDevice? requested = null;
        bool openDesktopAfterConnect = false;
        bool viewOnly = false;
        bool launchedDesktop = false;
        bool retryAsViewer = watchOnly;
        bool talkOnly = false, retryAsCall = callOnly;
        var connected = false;
        var startingHost = false;
        var receivingInBackground = false;
        var invitationSettings = incoming ? DirectConnection.Invitations.Read() : default;
        var keepInvitation = new CheckBox
        {
            AutoSize = true,
            Checked = invitationSettings.KeepByDefault,
            Text = T("下次启动时恢复邀请")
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

        void Stop(bool keepReceiverStatus = false)
        {
            var previous = session;
            session = null;
            if (incoming && !keepReceiverStatus)
            {
                receiver.Stop();
                RenderHostStatus();
            }
            if (launchedDesktop) revokeAgentAccess?.Invoke();
            launchedDesktop = false;
            voice?.Detach();
            previous?.Dispose();
            connected = false;
            profile = null;
            peerId = null;
            if (!incoming) SetActiveComputer(null);
            openDesktopAfterConnect = false;
            viewOnly = talkOnly = false;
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

        void SettingsUnavailable(bool revoking = false)
        {
            invitationSettings = default;
            var error = new InvitationStore.Unavailable();
            if (revoking) receiver.RevokeFailed(error);
            else receiver.Failed(error, false);
            notice.Text = receiver.ReconcileRevocation(invitationSettings) ?? error.Message;
            RenderHostStatus();
        }
        void RereadSettings()
        {
            if (ClosingAccess || session != null || startingHost) return;
            invitationSettings = DirectConnection.Invitations.Read();
            if (!invitationSettings.Available) SettingsUnavailable();
            else
            {
                keepInvitation.Checked = invitationSettings.KeepByDefault;
                if (receiver.ReconcileRevocation(invitationSettings) is { } hint) notice.Text = hint;
                else
                {
                    receiver.Stop();
                    notice.Text = invitationSettings.CanRestore
                        ? T("已找到固定邀请，请点击「恢复邀请」。") : T("生成邀请后，只分享给可信设备。");
                }
                RenderHostStatus();
            }
            refreshButtons();
        }
        if (incoming && !invitationSettings.Available) SettingsUnavailable();
        else if (incoming && !restore && (receiver.Phase == InvitationPhase.SettingsUnavailable || receiver.RevocationPending))
            RereadSettings();
        else if (incoming && !restore && receiver.RejectionNotice != null)
            notice.Text = receiver.RejectionNotice;
        else if (incoming && !restore && receiver.Phase == InvitationPhase.NeedsApproval && invitationSettings.CanRestore)
            notice.Text = T("启动被控服务需要确认。请点击「恢复邀请」。");
        else if (incoming && !restore && receiver.Phase == InvitationPhase.Failed)
            notice.Text = T("上次邀请未就绪。请检查网络和被控服务后重试。");
        var readSettings = DirectAction(T("重新读取"), RereadSettings, primary: true);
        var generate = DirectAction(T("生成连接码"), async () => await StartAsync(host: true), primary: true);
        Task RestoreInvitationAsync() => invitationSettings.Available
            ? StartAsync(host: true, start: InvitationStart.BackgroundRestore)
            : Task.CompletedTask;
        var resumeInvitation = DirectAction(T("恢复邀请"),
            async () => await StartAsync(host: true, start: InvitationStart.ManualRestore), primary: true);
        var filesOnly = DirectAction(T("仅传文件"), async () => await StartAsync(host: false));
        void StartDesktop()
        {
            if (Exiting || session is null || profile is null || presetBox.SelectedItem is not StreamPreset preset) return;
            var target = new RemoteDevice(T("直连设备"), DirectConnection.Address, "Desktop", "", "255.255.255.255");
            var args = RemoteConnections.StreamArguments(target, preset, desktopMouse.Checked, playAudioOnHost.Checked, settings.AdaptiveRate, viewOnly);
            revokeAgentAccess?.Invoke();
            session.Launch(profile, true, args);
            launchedDesktop = true;
            if (fixedCode.Length > 0 && peerId is Guid id && requested is null && storageAvailable)
                RememberDirectDevice(id, peerName, fixedCode);
        }
        var stream = DirectAction(T("进入桌面"), () => Execute(StartDesktop), primary: true);
        var disconnect = DirectAction(T("断开直连"), () => Execute(() =>
        {
            bool removeProfile = incoming && (session is null || (receivingInBackground && savingInvitation));
            // Cancel any queued recovery and close the live helper even if a
            // locked profile prevents removing the saved invitation below.
            if (incoming) receiver.Stop(revoked: true);
            Stop(keepReceiverStatus: incoming);
            output.Clear();
            if (removeProfile)
            {
                try
                {
                    DirectConnection.Invitations.Revoke();
                    keepInvitation.Checked = false;
                }
                catch (InvitationStore.Unavailable)
                {
                    pausedByUser = true;
                    SettingsUnavailable(revoking: true);
                    refreshButtons();
                    return;
                }
                catch (Exception error) when (error is IOException or UnauthorizedAccessException or System.Security.SecurityException)
                {
                    pausedByUser = true;
                    receiver.RevokeFailed(error);
                    invitationSettings = DirectConnection.Invitations.Read();
                    if (invitationSettings.Available) keepInvitation.Checked = invitationSettings.KeepByDefault;
                    notice.Text = receiver.ReconcileRevocation(invitationSettings);
                    RenderHostStatus();
                    refreshButtons();
                    return;
                }
            }
            if (incoming) RenderHostStatus();
            notice.Text = T(incoming ? "邀请已撤销。" : "已断开连接。");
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
                    clipboardReceiveAllowed = false;
                    if (DirectConnection.TryReadClipboard(value.AsSpan(receivedGeneration.Length + 1), out var received))
                    {
                        receivedClipboardText = received;
                        notice.Text = T("已收到设备共享的文字。");
                    }
                    else
                    {
                        receivedClipboardText = null;
                        notice.Text = T("收到的文字无效，请重新允许发送。");
                    }
                    break;
                default:
                    return false;
            }
            refreshButtons();
            return true;
        }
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
            if (voice?.Handle(status, value) == true) return;
            var wasReceiving = receivingInBackground;
            var wasConnected = connected;
            var codeChanged = false;
            switch (status)
            {
                case "offer":
                    talkOnly = false;
                    if (!DirectConnection.IsSignaledCode(value))
                        throw new InvalidOperationException(T("连接码格式无效，请重新复制完整内容。"));
                    ResetClipboard();
                    connected = false;
                    receivingInBackground = true;
                    codeChanged = output.Text != value;
                    if (codeChanged) output.Text = value;
                    notice.Text = invitationPublishedText;
                    break;
                case "fallback":
                    notice.Text = T("直连未成功，正在尝试 iroh 备用连接…");
                    return;
                case "connected":
                    ResetClipboard();
                    connected = true;
                    receivingInBackground = true;
                    talkOnly = value.StartsWith("talk-only ", StringComparison.Ordinal);
                    if (talkOnly) toolsOpen = false;
                    notice.Text = talkOnly ? T("仅语音 · 未开启桌面、键鼠或文件传输。") : DirectConnection.RouteNotice(value) ?? T("设备已连接。请只向可信设备分享邀请。");
                    break;
                case "waitingNetwork":
                    ResetClipboard();
                    connected = false;
                    receivingInBackground = true;
                    notice.Text = value switch
                    {
                        "busy" => T("邀请服务繁忙，稍后自动重试。"),
                        "denied" => T("邀请服务拒绝登记，请检查所用信令服务的访问设置。"),
                        "coordinator" => retryCoordinatorText,
                        _ => retryAddressText
                    };
                    break;
                case "fileReceived":
                    notice.Text = T("文件已接收并通过校验。");
                    break;
                default:
                    if (UpdateFolderStatus(status, value)) return;
                    UpdateClipboardStatus(status, value);
                    break;
            }
            var oldPhase = receiver.Phase;
            receiver.Observe(status, value);
            if (receiver.RegistrationBlocked && output.TextLength > 0)
            {
                // An open QR view observes changes to its source. A rejected
                // registration must not leave the previous code on display.
                output.Clear();
                codeChanged = true;
            }
            if (receiver.Phase != oldPhase) RenderHostStatus();
            if (wasConnected != connected) voice?.Connected(connected);
            if (wasReceiving != receivingInBackground || wasConnected != connected || codeChanged) refreshButtons();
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

        void CheckInvitationSettings(bool resumeSaved)
        {
            var latest = DirectConnection.Invitations.Read();
            latest.EnsureAvailable();
            if (resumeSaved)
            {
                if (!latest.CanRestore) throw new InvalidOperationException(T("未找到启用的固定邀请。"));
                keepInvitation.Checked = true;
            }
            else if (latest != invitationSettings)
                throw new InvalidOperationException(T("邀请设置已更改，请确认后重试。"));
            invitationSettings = latest;
        }

        async Task StartAsync(bool host, bool watch = false, InvitationStart start = InvitationStart.Create, bool call = false)
        {
            if (Exiting || lifetimeToken.IsCancellationRequested || (host && sessions.Stopping) ||
                session is not null || startingHost) return;
            bool resumeSaved = start != InvitationStart.Create;
            bool background = start is InvitationStart.BackgroundRestore or InvitationStart.Retry;
            if (background && (pausedByUser || receiver.RevocationPending)) return;
            if (background && (sharedFile != null || uploadDestination != null)) return;
            if (host)
            {
                receiver.Begin(start == InvitationStart.Retry);
                RenderHostStatus();
            }
            int generation = sessions.Generation;
            // Bind the mode to this tunnel. A second click must never promote
            // a viewer or resume the previous session's transfer queue.
            viewOnly = !host && watch;
            retryAsViewer = viewOnly;
            talkOnly = retryAsCall = !host && call;
            if (talkOnly)
            {
                openDesktopAfterConnect = false;
                if (watch || !input.Text.Trim().StartsWith("LD-F-", StringComparison.Ordinal))
                {
                    requested = null;
                    notice.Text = T("仅语音需要两台新版电脑和普通固定连接码。");
                    refreshButtons();
                    return;
                }
            }
            if (viewOnly || talkOnly) fileQueue = null;
            try
            {
                if (host) CheckInvitationSettings(resumeSaved);
                if (host && RemoteConnections.GetHostServiceStatus() != ServiceControllerStatus.Running)
                {
                    startingHost = true;
                    notice.Text = T("正在启动被控服务…");
                    refreshButtons();
                    await sessions.TrackAsync(StartInvitationService(start, RemoteConnections.EnsureHostServiceRunningAsync));
                    if (lifetimeToken.IsCancellationRequested || Exiting || !sessions.CanComplete(generation)) return;
                    RefreshHostStatus();
                    CheckInvitationSettings(resumeSaved);
                }
                savingInvitation = host && (resumeSaved || keepInvitation.Checked);
                if (host && !resumeSaved)
                    DirectConnection.Invitations.PrepareNew(invitationSettings, keepInvitation.Checked);
                notice.Text = T(host ? "正在准备邀请…" : talkOnly ? "正在建立仅语音连接…" : viewOnly ? "正在建立仅观看连接…" : "正在连接…");
                session = DirectConnection.Open(host, sharedFile, uploadDestination, savingInvitation,
                    useIroh: !host && DirectConnection.IsIrohCode(input.Text.Trim()), talkOnly: talkOnly);
                if (host) pausedByUser = false;
                voice?.Attach(session, talkOnly: viewOnly || talkOnly);
            }
            catch (Exception error) when (error is IOException or UnauthorizedAccessException or System.Security.SecurityException or
                System.Runtime.InteropServices.ExternalException or InvalidOperationException or System.ServiceProcess.TimeoutException)
            {
                requested = null;
                openDesktopAfterConnect = false;
                viewOnly = false;
                if (!dialog.IsDisposed && !lifetimeToken.IsCancellationRequested && !Exiting)
                {
                    if (host)
                    {
                        if (error is InvitationStore.Unavailable) invitationSettings = default;
                        receiver.Failed(error, false);
                        RenderHostStatus();
                    }
                    notice.Text = error is Win32Exception { NativeErrorCode: 1223 }
                        ? T("Windows 已取消启动被控服务。允许后可恢复已保存的邀请。")
                        : error.Message;
                }
            }
            finally
            {
                startingHost = false;
                if (!dialog.IsDisposed) refreshButtons();
            }
            if (session is not { } current) return;
            output.Clear();
            refreshButtons();
            await MonitorAsync(current, async () =>
            {
                if (host)
                {
                    (string State, string Value)? lastNotification = null;
                    while (ReferenceEquals(current, session))
                    {
                        var notification = await current.ReadAsync(lifetimeToken);
                        if (!ReferenceEquals(current, session)) return;
                        if (SuppressDuplicateInvitation(lastNotification, notification)) continue;
                        lastNotification = notification;
                        UpdateInvitation(notification.State, notification.Value);
                    }
                    return;
                }
                var codeToSend = input.Text.Trim();
                if (!DirectConnection.IsSignaledCode(codeToSend))
                    throw new InvalidOperationException(T("请粘贴完整的 LinkDesk 连接码。"));
                fixedCode = DirectConnection.IsFixedCode(codeToSend) ? codeToSend : "";
                if (talkOnly && fixedCode.Length > 0)
                {
                    // Voice-only never queries the streaming server. Match the
                    // locally saved invitation or leave one-time access intact.
                    foreach (var device in settings.Devices)
                    {
                        if (device.DirectId is not Guid id) continue;
                        try
                        {
                            if (DirectConnection.ReadInvitation(device) != fixedCode) continue;
                            voice?.SetProfile(DirectConnection.ProfilePath(id));
                            break;
                        }
                        catch (InvalidOperationException) { }
                    }
                }
                connectingQueueKey = current.IsIroh || viewOnly || talkOnly ? null : DirectTransferQueue.InvitationKey(codeToSend);
                await current.SendAsync(codeToSend);
                await FinishAsync(current);
            });
        }

        async Task FinishAsync(DirectConnection current)
        {
            var route = await current.WaitForAsync("connected", lifetimeToken, () =>
            {
                if (ReferenceEquals(current, session))
                    notice.Text = T("直连未成功，正在尝试 iroh 备用连接…");
            });
            if (!ReferenceEquals(current, session)) return;
            if (talkOnly)
            {
                if (!route.StartsWith("talk-only ", StringComparison.Ordinal) || voice is null)
                    throw new InvalidOperationException(T("仅语音需要两台新版电脑和普通固定连接码。"));
                input.Clear();
                connected = true;
                voice.Connected(true);
                notice.Text = T("仅语音 · 未开启桌面、键鼠或文件传输。") + " " + DirectConnection.RouteNotice(route[10..]);
                voice.DialTalkOnly(message =>
                {
                    if (!ReferenceEquals(session, current) || dialog.IsDisposed) return;
                    Stop();
                    notice.Text = message;
                    refreshButtons();
                });
                refreshButtons();
                while (ReferenceEquals(current, session))
                {
                    var (state, value) = await current.ReadAsync(lifetimeToken);
                    if (!ReferenceEquals(current, session)) return;
                    if (!voice.Handle(state, value)) throw new InvalidOperationException(T("语音已结束。"));
                }
                return;
            }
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
            voice?.SetProfile(profile);
            peerName = hostInfo?.Name ?? "";
            peerId = hostInfo?.Id;
            SetActiveComputer(peerId);
            if (current.IsIroh || viewOnly) fileQueue = null;
            if (connectingQueueKey is { } key)
            {
                if (!fileQueues.TryGetValue(key, out fileQueue))
                {
                    fileQueue = new DirectTransferQueue();
                    fileQueues.Add(key, fileQueue);
                }
            }
            if ((current.IsIroh || viewOnly) && profile is null)
                throw new InvalidOperationException(T("被控服务不可用，请检查服务状态。"));
            receivingFiles = !current.IsIroh && !viewOnly;
            output.Clear();
            input.Clear();
            connected = true;
            voice?.Connected(true);
            notice.Text = viewOnly ? T("仅观看 · 不发送键鼠输入。按 Esc 退出画面，按 F11 切换全屏。") :
                current.IsIroh ? T("iroh 已直连，可以进入桌面。") :
                DirectConnection.RouteNotice(route) is { } pathNotice ? pathNotice :
                profile is not null ? T("已连接，可以进入桌面。") : T("已连接，可以传输文件。");
            refreshButtons();
            if ((requested is not null || openDesktopAfterConnect) && profile is not null) Execute(StartDesktop);
            openDesktopAfterConnect = false;
            await RunNextFileTransferAsync(current);
            while (ReferenceEquals(current, session))
            {
                var (state, value) = await current.ReadAsync(lifetimeToken);
                if (!ReferenceEquals(current, session)) return;
                if (state == "closed") throw new InvalidOperationException(T("UDP 直连已断开。"));
                if (voice?.Handle(state, value) == true) continue;
                // A viewer may opt into a separately authorized two-way
                // call. Never process file, folder or clipboard events here.
                if (viewOnly) continue;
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

        bool CanRecoverInvitation()
        {
            if (!incoming || !savingInvitation || !keepInvitation.Checked ||
                ClosingAccess || pausedByUser || lifetimeToken.IsCancellationRequested) return false;
            invitationSettings = DirectConnection.Invitations.Read();
            if (invitationSettings.Available) keepInvitation.Checked = invitationSettings.KeepByDefault;
            return invitationSettings.CanRestore;
        }

        async Task RecoverInvitationAsync(int generation)
        {
            if (!await receiver.WaitAsync(lifetimeToken) || !sessions.CanComplete(generation) ||
                receiver.Phase != InvitationPhase.Retrying || !ReferenceEquals(dialog, directReceiveDialog) ||
                session != null || startingHost || dialog.IsDisposed || lifetimeToken.IsCancellationRequested) return;
            if (!CanRecoverInvitation() || sharedFile != null || uploadDestination != null)
            {
                if (!invitationSettings.Available) SettingsUnavailable();
                else
                {
                    receiver.Stop();
                    notice.Text = T("自动恢复已取消。");
                    RenderHostStatus();
                }
                refreshButtons();
                return;
            }
            await StartAsync(host: true, start: InvitationStart.Retry);
        }

        async Task MonitorAsync(DirectConnection current, Func<Task> operation)
        {
            try { await operation(); }
            catch (Exception error) when (error is IOException or UnauthorizedAccessException or InvalidOperationException or
                JsonException or OperationCanceledException or HttpRequestException or System.Xml.XmlException)
            {
                if (!ReferenceEquals(current, session) || dialog.IsDisposed) return;
                bool retry = incoming && receiver.Failed(error, CanRecoverInvitation());
                Stop(keepReceiverStatus: incoming);
                output.Clear();
                notice.Text = error is HttpRequestException or System.Xml.XmlException or OperationCanceledException
                    ? T("被控服务不可用，请检查服务状态。") : error.Message;
                if (incoming)
                {
                    if (!invitationSettings.Available) SettingsUnavailable();
                    else if (receiver.RejectionNotice != null) notice.Text = receiver.RejectionNotice;
                    else if (retry)
                    {
                        // A restarted helper receives only the saved profile.
                        // Never restore transient file grants or destinations.
                        sharedFile = uploadDestination = null;
                        notice.Text = receiver.Notice!;
                    }
                    RenderHostStatus();
                }
                refreshButtons();
                if (retry) _ = RecoverInvitationAsync(sessions.Generation);
            }
        }

        var content = new BufferedGrid
        {
            Dock = DockStyle.Top, AutoSize = true, ColumnCount = 1, Padding = new Padding(22, 20, 22, 14),
            BackColor = Canvas
        };
        content.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 100));
        content.ClientSizeChanged += (_, _) =>
        {
            int width = content.ClientSize.Width - content.Padding.Horizontal;
            if (width > 0 && notice.MaximumSize.Width != width) notice.MaximumSize = new Size(width, 0);
        };
        var heading = FixedHeading(T(incoming ? "邀请连接" : "连接其他电脑"), 17, 39);
        var outputActions = Row(resumeInvitation, generate, readSettings);
        var showQr = new InvitationTile(true, T("扫码连接"), T("手机或平板"), () => Execute(() => ShowInvitationQr(dialog, output)));
        var copy = new InvitationTile(false, T("复制连接码"), T("发送给对方"), () => Execute(() =>
        {
            Clipboard.SetText(output.Text);
            notice.Text = T("连接码已复制，请只发给可信设备。");
        }));
        void EnsureRoom()
        {
            if (dialog.WindowState != FormWindowState.Normal) return;
            var available = Screen.FromControl(dialog).WorkingArea.Bottom - dialog.Top;
            var height = content.PreferredSize.Height + dialog.Height - dialog.ClientSize.Height;
            dialog.Height = Math.Max(dialog.Height, Math.Min(available, height));
        }
        var reveal = DirectAction(T("显示连接码"), () =>
        {
            revealCode = !revealCode;
            refreshButtons();
            if (revealCode)
            {
                output.Select(0, 0);
                output.ScrollToCaret();
                EnsureRoom();
            }
        });
        var copyActions = Grid(2, 1);
        copyActions.Dock = DockStyle.Top;
        copyActions.Height = 94;
        copyActions.Margin = new Padding(0, 0, 0, 14);
        copyActions.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 50));
        copyActions.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 50));
        copyActions.Controls.Add(showQr, 0, 0);
        copyActions.Controls.Add(copy, 1, 0);
        var tools = DirectAction(T("文件与剪贴板"), () =>
        {
            toolsOpen = !toolsOpen;
            refreshButtons();
            if (toolsOpen) EnsureRoom();
        });
        voice = new VoiceControls(this, dialog, incoming, EnsureRoom, () => refreshButtons());
        var secondary = Row(reveal, tools, voice.Toggle);
        secondary.WrapContents = true;
        var divider = Rule();
        divider.Dock = DockStyle.Top;
        divider.Margin = new Padding(0, 5, 0, 12);
        var fileSettings = Row(chooseSharedFile, chooseUploadDestination);
        fileSettings.WrapContents = true;
        var folderHostSettings = Row(chooseSharedFolder, chooseFolderDestination);
        var clipboardActions = Row(shareClipboard, clearClipboard);
        var clipboardReceiveActions = Row(allowClipboardReceive, copyReceivedClipboard);
        async Task ConnectDesktopAsync(bool watch)
        {
            if (session is not null || startingHost || !DirectConnection.IsSignaledCode(input.Text.Trim())) return;
            openDesktopAfterConnect = true;
            await StartAsync(host: false, watch: watch);
        }
        var connectDesktop = DirectAction(T("连接并进入桌面"), async () => await ConnectDesktopAsync(false), primary: true);
        var watchDesktop = DirectAction(T("仅观看"), async () => await ConnectDesktopAsync(true));
        var callButton = DirectAction(T("仅语音"), async () => await StartAsync(host: false, call: true));
        var inputActions = Row(connectDesktop, callButton, watchDesktop, filesOnly);
        inputActions.WrapContents = true;
        var sessionActions = Row(stream, receiveFile, uploadFile, cancelFile, hideInvitation, disconnect);
        foreach (var group in new[] { sessionActions, folderHostSettings, clipboardActions, clipboardReceiveActions })
            group.WrapContents = true;
        hideInvitation.BackColor = Accent;
        hideInvitation.ForeColor = Color.White;
        hideInvitation.FlatAppearance.MouseOverBackColor = Color.FromArgb(167, 56, 15);
        disconnect.ForeColor = Accent;
        foreach (var button in new[] { disconnect, tools, reveal })
        {
            button.FlatAppearance.BorderSize = 1;
            button.BackColor = Color.White;
        }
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
        Control[] rows = [heading, notice, outputActions, keepInvitation, copyActions, output, secondary, voice.Hint, voice.Actions, fileSettings,
            folderHostSettings, shareCaption, uploadCaption, clipboardActions, clipboardReceiveActions, input, inputActions,
            divider, sessionActions, folderActions, fileProgress, fileQueueActions, fileQueueView, fileQueueDetail];
        refreshButtons = () =>
        {
            bool creating = incoming && session is null;
            if (creating && !startingHost && invitationSettings.Available)
            {
                var latest = DirectConnection.Invitations.Read();
                if (!latest.Available) SettingsUnavailable();
                else if (latest != invitationSettings)
                {
                    invitationSettings = latest;
                    keepInvitation.Checked = latest.KeepByDefault;
                }
            }
            bool canRestore = creating && invitationSettings.CanRestore;
            bool canGenerate = creating && invitationSettings.Available && !canRestore;
            outputActions.Visible = creating;
            keepInvitation.Visible = canGenerate;
            readSettings.Visible = creating && !invitationSettings.Available;
            fileSettings.Visible = toolsOpen && incoming && (session is null || sharedFile is not null || uploadDestination is not null);
            folderHostSettings.Visible = toolsOpen && incoming && (connected || receivingInBackground);
            clipboardActions.Visible = clipboardReceiveActions.Visible = toolsOpen && incoming && connected && clipboardSession is not null;
            shareClipboard.Enabled = clearClipboard.Enabled = !clipboardPending;
            clearClipboard.Visible = clipboardShared;
            allowClipboardReceive.Text = T(clipboardReceiveAllowed ? "取消接收文字" : "允许接收一段文字");
            allowClipboardReceive.Enabled = !clipboardPending;
            copyReceivedClipboard.Visible = receivedClipboardText is not null;
            bool hasOutput = incoming && session is not null && DirectConnection.IsSignaledCode(output.Text);
            copyActions.Visible = hasOutput;
            secondary.Visible = incoming || (connected && session is { IsIroh: false });
            tools.Visible = incoming && !talkOnly;
            voice.Refresh(connected);
            output.Visible = hasOutput && revealCode;
            reveal.Visible = hasOutput;
            reveal.Text = T(revealCode ? "隐藏连接码" : "显示连接码");
            tools.Text = T(toolsOpen ? "收起工具" : "文件与剪贴板");
            input.Visible = inputActions.Visible = !incoming && session is null;
            bool oneCode = DirectConnection.IsSignaledCode(input.Text.Trim());
            connectDesktop.Enabled = watchDesktop.Enabled = oneCode && session is null && !startingHost;
            // Retrying with Enter must never promote a failed viewer to control.
            callButton.Enabled = connectDesktop.Enabled && input.Text.Trim().StartsWith("LD-F-", StringComparison.Ordinal);
            if (!incoming) dialog.AcceptButton = session is null ? retryAsCall ? callButton : retryAsViewer ? watchDesktop : connectDesktop : null;
            filesOnly.Visible = !DirectConnection.IsIrohCode(input.Text.Trim());
            filesOnly.Enabled = connectDesktop.Enabled && !DirectConnection.IsIrohCode(input.Text.Trim());
            generate.Enabled = canGenerate && !startingHost;
            bool invitationSaved = invitationSettings.HasProfile;
            resumeInvitation.Visible = canRestore;
            generate.Visible = canGenerate;
            divider.Visible = incoming && (receivingInBackground || invitationSaved);
            resumeInvitation.Enabled = canRestore && !startingHost;
            keepInvitation.Enabled = canGenerate && !startingHost && !invitationSaved;
            disconnect.Visible = session is not null || (incoming && invitationSaved);
            disconnect.Enabled = !startingHost && (!savingInvitation || receivingInBackground || session is null);
            disconnect.Text = T(incoming ? "撤销邀请" : "断开直连");
            hideInvitation.Visible = receivingInBackground || (incoming && receiver.Phase == InvitationPhase.Retrying);
            stream.Text = T(viewOnly ? "仅观看" : "进入桌面");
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
            refreshFileQueue();
        };
        for (var index = 0; index < rows.Length; index++)
        {
            content.RowStyles.Add(new RowStyle(SizeType.AutoSize));
            content.Controls.Add(rows[index], 0, index);
        }
        var viewport = new Panel { Dock = DockStyle.Fill, AutoScroll = true, BackColor = Canvas };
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
            if (args.CloseReason != CloseReason.UserClosing || !incoming ||
                (!receivingInBackground && receiver.Phase != InvitationPhase.Retrying)) return;
            args.Cancel = true;
            dialog.Hide();
        };
        void ReleaseSession(object? sender, EventArgs args)
        {
            dialog.Disposed -= ReleaseSession;
            if (incoming) { directReceiveDialog = null; restoreDirectReceiver = null; }
            else { directDialog = null; directClientInUse = null; reconnectDevice = null; connectByCode = null; }
            lifetime.Cancel();
            Stop(keepReceiverStatus: incoming && !ClosingAccess && receiver.NeedsAttention);
            voice.Dispose();
            lifetime.Dispose();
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
            // A guest can be sending just files without starting a desktop,
            // saving a device ID, or even receiving the host metadata.
            directClientInUse = () => session is not null;
            connectByCode = async (code, watch, call) =>
            {
                if (session is not null)
                {
                    notice.Text = T("直连会话正在使用中。切换电脑前请先断开。");
                    return;
                }
                input.Text = code;
                openDesktopAfterConnect = !call;
                await StartAsync(host: false, watch: watch, call: call);
            };
            reconnectDevice = async (device, watch, call) =>
            {
                if (session is not null)
                {
                    if (talkOnly || call) notice.Text = T("请先结束当前连接再切换模式。");
                    else if (viewOnly != watch) notice.Text = T("请先断开当前连接，再切换观看或控制模式。");
                    else if (connected && peerId == device.DirectId) Execute(StartDesktop);
                    else notice.Text = T("直连会话正在使用中。切换电脑前请先断开。");
                    return;
                }
                try { input.Text = DirectConnection.ReadInvitation(device); }
                catch (InvalidOperationException error) { notice.Text = error.Message; return; }
                requested = call ? null : device;
                await StartAsync(host: false, watch: watch, call: call);
            };
        }
        refreshButtons();
        dialog.AutoScaleDimensions = new SizeF(96, 96);
        dialog.AutoScaleMode = AutoScaleMode.Dpi;
        dialog.ResumeLayout(true);
        var area = Screen.FromControl(this).WorkingArea;
        var size = dialog.Size;
        dialog.Location = new Point(
            Math.Clamp(Left + (Width - size.Width) / 2, area.Left, Math.Max(area.Left, area.Right - size.Width)),
            Math.Clamp(Top + (Height - size.Height) / 2, area.Top, Math.Max(area.Top, area.Bottom - size.Height)));
        dialog.Owner = this;
        dialog.VisibleChanged += (_, _) =>
        {
            if (dialog.Visible) return;
            if (incoming && revealCode && !dialog.Disposing && !dialog.IsDisposed)
            {
                revealCode = false;
                output.Hide();
                reveal.Text = T("显示连接码");
            }
            QueueWindowRepaint();
        };
        if (restore) _ = RestoreInvitationAsync();
        else
        {
            dialog.Show();
            if (saved is not null) reconnectDevice?.Invoke(saved, watchOnly, callOnly);
            if (invitation is not null) connectByCode?.Invoke(invitation, watchOnly, callOnly);
        }
    }
}

