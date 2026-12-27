using static LinkDesk.UiText;

namespace LinkDesk;

internal sealed partial class MainWindow
{
    private readonly HashSet<VoiceController> voiceCalls = [];

    private static Button VoiceButton(string label, Action action, Action<Action>? guard,
        bool primary = false, bool floating = false)
    {
        var button = StyledButton(T(label), primary);
        button.UseMnemonic = false;
        button.AutoSize = true;
        if (floating) button.Padding = new Padding(10, 2, 10, 2);
        else
        {
            button.AutoSizeMode = AutoSizeMode.GrowAndShrink;
            button.MinimumSize = new Size(0, 35);
            button.Padding = new Padding(8, 4, 8, 4);
        }
        button.Click += (_, _) =>
        {
            if (guard == null) action();
            else guard(action);
        };
        return button;
    }

    // The invitation and the floating indicator share the same actions.
    // Unparented buttons also exercise the real click handlers off screen.
    internal sealed class VoiceButtons
    {
        public Button? Talk { get; }
        public Button? Microphone { get; }
        public Button? Devices { get; }
        public Button Mute { get; }
        public Button Confirm { get; }
        public Button End { get; }
        private VoiceController? current;

        public VoiceButtons(bool host = false, Action<VoiceMode>? begin = null, Action<Action>? guard = null,
            Action<VoiceController>? chooseDevices = null)
        {
            bool floating = begin == null;
            if (begin != null)
            {
                Talk = VoiceButton(host ? "允许一次语音通话" : "语音通话",
                    () => { if (current?.CanStart == true) begin(VoiceMode.Talk); }, guard, true);
                Microphone = VoiceButton(host ? "允许一次远程麦克风" : "远程麦克风",
                    () => { if (current?.CanStartMicrophone == true) begin(VoiceMode.Microphone); }, guard);
            }
            if (chooseDevices != null)
                Devices = VoiceButton("通话设备", () =>
                {
                    if (current is { Devices: not null } active) chooseDevices(active);
                }, guard, false, floating);
            Mute = VoiceButton("静音", () => current?.ToggleMute(), guard, false, floating);
            Confirm = VoiceButton("确认开启麦克风", () => current?.ConfirmUnmute(), guard, true, floating);
            End = VoiceButton("结束", () => current?.HangUp(), guard, floating, floating);
            Update(null);
        }

        public void Update(VoiceController? voice)
        {
            current = voice;
            if (End.IsDisposed || End.Disposing) return;
            if (Talk != null) Talk.Visible = voice?.CanStart == true;
            if (Microphone != null) Microphone.Visible = voice?.CanStartMicrophone == true;
            if (Devices != null) Devices.Visible = voice?.Devices != null;
            End.Visible = voice?.Busy == true;
            End.Text = T(voice?.Stage is VoiceStage.Armed or VoiceStage.Arming ? "取消授权" : "结束");
            Mute.Visible = voice?.CanMute == true;
            Mute.Text = T(voice?.ConfirmingUnmute == true ? "取消" :
                voice?.Stage == VoiceStage.Muted ? "取消静音" : "静音");
            Confirm.Visible = voice?.ConfirmingUnmute == true;
        }
    }

    // Visible even when "Receive in background" hid the invitation dialog.
    // This window never takes focus from the active remote desktop.
    private sealed class VoiceIndicator : Form
    {
        private readonly Label title = Note("");
        private readonly Label detail = Note("");
        private readonly VoiceButtons buttons;
        private readonly VoiceController voice;

        protected override bool ShowWithoutActivation => true;

        public VoiceIndicator(MainWindow window, VoiceController voice, Font font, Icon? icon)
        {
            this.voice = voice;
            buttons = new VoiceButtons(guard: window.Guard,
                chooseDevices: active => window.ShowVoiceDevices(this, active));
            Text = T("LinkDesk · 语音");
            Font = font;
            Icon = icon;
            TopMost = true;
            StartPosition = FormStartPosition.Manual;
            FormBorderStyle = FormBorderStyle.FixedToolWindow;
            ShowInTaskbar = false;
            BackColor = Canvas;
            AutoSize = true;
            AutoSizeMode = AutoSizeMode.GrowAndShrink;
            AutoScaleDimensions = new SizeF(96, 96);
            AutoScaleMode = AutoScaleMode.Dpi;
            title.ForeColor = Accent;
            title.Margin = new Padding(0, 6, 12, 0);
            detail.MaximumSize = new Size(342, 0);
            detail.UseMnemonic = false;
            detail.Margin = Padding.Empty;
            var body = new FlowLayoutPanel
            {
                AutoSize = true, AutoSizeMode = AutoSizeMode.GrowAndShrink,
                FlowDirection = FlowDirection.TopDown, WrapContents = false,
                Padding = new Padding(14, 10, 8, 12), Dock = DockStyle.Fill
            };
            body.Controls.Add(Row(title, buttons.Mute, buttons.Devices!, buttons.End));
            body.Controls.Add(detail);
            body.Controls.Add(buttons.Confirm);
            Controls.Add(body);
            FormClosing += (_, args) =>
            {
                if (args.CloseReason == CloseReason.UserClosing && voice.Live)
                {
                    args.Cancel = true;
                    voice.HangUp();
                }
            };
        }

        public void UpdateCall()
        {
            buttons.Update(voice.Live ? voice : null);
            if (!voice.Live) { Hide(); return; }
            var muted = voice.Stage == VoiceStage.Muted;
            title.Text = "●  " + (muted ? T("麦克风已静音") : voice.Label);
            detail.Text = voice.Notice;
            if (!Visible)
            {
                var bounds = Screen.FromPoint(Cursor.Position).WorkingArea;
                Location = new Point(bounds.Left + 18, bounds.Top + 18);
                Show();
            }
        }
    }

    private sealed class VoiceControls : IDisposable
    {
        private readonly MainWindow window;
        private readonly Form dialog;
        private readonly bool host;
        private readonly System.Windows.Forms.Timer timer = new() { Interval = 500 };
        private readonly VoiceButtons buttons;
        private readonly Action makeRoom;
        private readonly CheckBox? paired;
        private readonly Action update;
        private VoiceController? controller;
        private VoiceIndicator? indicator;
        private bool expanded;
        public readonly Button Toggle;
        public readonly Label Hint = Note("");
        public readonly FlowLayoutPanel Actions;

        public VoiceControls(MainWindow window, Form dialog, bool host, Action makeRoom, Action update)
        {
            this.window = window;
            this.dialog = dialog;
            this.host = host;
            this.makeRoom = makeRoom;
            this.update = update;
            Toggle = VoiceButton("语音与麦克风", () =>
            {
                expanded = !expanded;
                update();
                if (expanded) makeRoom();
            }, window.Guard);
            buttons = new VoiceButtons(host, Begin, window.Guard);
            var devices = VoiceButton("通话设备", () => window.ShowVoiceDevices(dialog), window.Guard);
            Actions = Row(devices, buttons.Talk!, buttons.Microphone!, buttons.Mute, buttons.End, buttons.Confirm);
            if (host)
            {
                paired = new CheckBox { Text = T("已配对设备免确认"), Checked = VoicePairing.Enabled,
                    AutoSize = true, AutoCheck = false, Margin = new Padding(6, 10, 8, 6) };
                paired.Click += (_, _) => window.Guard(() =>
                {
                    if (!paired.Checked && window.HasIncomingControl()) return;
                    var enable = !paired.Checked;
                    VoicePairing.Enabled = enable;
                    paired.Checked = enable;
                    controller?.SetPairedAccess(enable);
                    update();
                });
                Actions.Controls.Add(paired);
                Actions.Controls.SetChildIndex(paired, 0);
            }
            Actions.WrapContents = true;
            Hint.Dock = DockStyle.Fill;
            Hint.UseMnemonic = false;
            Hint.MaximumSize = Size.Empty;
            timer.Tick += (_, _) => controller?.CheckTimeout();
        }

        private void Begin(VoiceMode mode)
        {
            if (window.voiceCalls.Any(x => x.Busy && x != controller))
            {
                Hint.Text = T("请先结束另一端的语音或取消已有授权。");
                return;
            }
            controller?.Start(mode);
        }

        public void Attach(DirectConnection session, bool talkOnly)
        {
            Detach();
            if (session.IsIroh) return;
            var control = new VoiceController(host, session.SendAsync, Changed,
                conflictingHost: () => window.HasIncomingControl(controller), talkOnly: talkOnly);
            session.OnVoiceFrame = control.Receive;
            controller = control;
            window.voiceCalls.Add(control);
            if (host && paired?.Checked == true) control.SetPairedAccess(true);
        }

        public void SetProfile(string? profile)
        {
            if (controller != null && !host) controller.Profile = profile;
        }

        private Action<string>? onTalkEnded;

        public void DialTalkOnly(Action<string> ended)
        {
            if (controller?.CanStart != true || window.voiceCalls.Any(x => x.Busy && x != controller))
                throw new InvalidOperationException(T("请先结束另一端的语音或取消已有授权。"));
            expanded = true;
            onTalkEnded = ended;
            controller.Start(VoiceMode.Talk);
        }

        public void Connected(bool value)
        {
            controller?.Connected(value);
            if (host && value) window.ReceivingControl();
        }
        public bool Handle(string state, string value) => controller?.Handle(state, value) == true;

        private void Changed()
        {
            if (controller == null || dialog.IsDisposed || dialog.Disposing) return;
            if (!controller.Busy && onTalkEnded is { } ended)
            {
                onTalkEnded = null;
                var message = controller.Notice;
                dialog.BeginInvoke(new Action(() => ended(message)));
            }
            timer.Enabled = controller.Busy;
            if (controller.Live && indicator is not { IsDisposed: false })
                indicator = new VoiceIndicator(window, controller, dialog.Font, dialog.Icon);
            if (indicator is { IsDisposed: false, Disposing: false }) indicator.UpdateCall();
            update();
            if (expanded && dialog.Visible) makeRoom();
        }

        public void Refresh(bool connected)
        {
            var voice = controller;
            buttons.Update(voice);
            Toggle.Visible = voice != null && (host || connected);
            if (voice == null)
            {
                Hint.Visible = Actions.Visible = false;
                return;
            }
            Toggle.Text = voice.Busy ? "● " + voice.Label : T(expanded ? "收起语音设置" :
                voice.TalkOnly ? "语音通话" : "语音与麦克风");
            Toggle.ForeColor = voice.Busy ? Accent : Ink;
            Hint.Visible = expanded;
            Actions.Visible = expanded && (host || voice.CanStart || voice.Busy);
            if (paired != null) paired.Enabled = paired.Checked || !connected;
            Hint.Text = voice.Notice.Length > 0 ? voice.Notice : host
                ? T(paired?.Checked == true ? "已配对设备可直接发起通话或共享麦克风。通话会开启本机麦克风，新设备首次连接需提前允许。" :
                    "请在连接前允许一次通话或远程麦克风。授权仅限下一次连接，5 分钟有效。")
                : T(voice.TalkOnly ? "已配对设备可直接通话。通话不会开启远程麦克风或键鼠控制。" :
                    "语音通话可双向交谈。远程麦克风只将本机声音送至对方的虚拟麦克风。");
        }

        public void Detach()
        {
            onTalkEnded = null;
            timer.Stop();
            buttons.Update(null);
            if (controller != null)
            {
                window.voiceCalls.Remove(controller);
                controller.Dispose();
                controller = null;
            }
            indicator?.Dispose();
            indicator = null;
            expanded = false;
        }

        public void Dispose()
        {
            Detach();
            timer.Dispose();
        }
    }
}
