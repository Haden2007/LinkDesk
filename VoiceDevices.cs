using NAudio.CoreAudioApi;
using System.Text.Json;
using static LinkDesk.UiText;

namespace LinkDesk;

// Store endpoint IDs, never their mutable, potentially duplicated friendly names.
internal sealed record VoiceDevices(string Input, string Output)
{
    public static readonly VoiceDevices Default = new("", "");
    private static string Settings => Path.Combine(Environment.GetFolderPath(
        Environment.SpecialFolder.LocalApplicationData), "LinkDesk", "voice-devices.json");

    internal static VoiceDevices Read(string path)
    {
        try
        {
            using var file = File.OpenRead(path);
            if (file.Length <= 16384 && JsonSerializer.Deserialize<VoiceDevices>(file)
                is { Input.Length: <= 2048, Output.Length: <= 2048 } saved) return saved;
        }
        catch (Exception e) when (e is FileNotFoundException or DirectoryNotFoundException) { return Default; }
        catch (Exception e) when (e is JsonException or IOException or UnauthorizedAccessException) { }
        throw new VoiceRouteException(T("无法读取通话设备，请重新选择并保存。"));
    }

    public static VoiceDevices Load() => Read(Settings);
    public void Save() => Write(Settings);
    internal void Write(string path)
    {
        Directory.CreateDirectory(Path.GetDirectoryName(path)!);
        var tmp = path + "." + Guid.NewGuid().ToString("N") + ".tmp";
        try
        {
            File.WriteAllBytes(tmp, JsonSerializer.SerializeToUtf8Bytes(this));
            File.Move(tmp, path, true);
        }
        finally { File.Delete(tmp); }
    }

    public static MMDevice Open(MMDeviceEnumerator devices, DataFlow flow, string id)
    {
        MMDevice? device = null;
        try
        {
            device = id.Length == 0 ? devices.GetDefaultAudioEndpoint(flow, Role.Communications) : devices.GetDevice(id);
            if (device.State == DeviceState.Active && device.DataFlow == flow &&
                (id.Length == 0 || StringComparer.OrdinalIgnoreCase.Equals(id, device.ID)) &&
                !VoiceRoutes.IsVirtual(VoiceRoutes.Describe(device))) return device;
        }
        catch (Exception e) when (e is System.Runtime.InteropServices.COMException or ArgumentException or InvalidOperationException) { }
        device?.Dispose();
        throw new VoiceRouteException(T(flow == DataFlow.Capture ?
            "所选麦克风不可用，请重新选择通话设备。" : "所选扬声器不可用，请重新选择通话设备。"));
    }

    internal sealed record Choice(string Id, string Label, bool Available = true)
    {
        public override string ToString() => Label;
    }

    internal static void Populate(ComboBox box, IEnumerable<VoiceEndpoint> endpoints, string selected)
    {
        box.Items.Clear();
        box.Items.Add(new Choice("", T("跟随系统默认通讯设备")));
        var index = selected.Length == 0 ? 0 : -1;
        foreach (var e in endpoints.Where(e => e.Id.Length > 0 && !VoiceRoutes.IsVirtual(e)))
        {
            int added = box.Items.Add(new Choice(e.Id, e.Label.Length > 0 ? e.Label : e.Device));
            if (StringComparer.OrdinalIgnoreCase.Equals(e.Id, selected)) index = added;
        }
        if (index < 0) index = box.Items.Add(new Choice(selected, T("原设备已断开，请重新选择"), false));
        box.SelectedIndex = index;
    }
}

internal sealed partial class MainWindow
{
    private void ShowVoiceDevices(Form owner, VoiceController? active = null)
    {
        // A picker stays bound to the call that opened it. Never turn a
        // hanging-up call's Apply into a persistent preferences change.
        active ??= voiceCalls.FirstOrDefault(v => v.Devices != null);
        int revision = active?.Revision ?? -1;
        bool changing = false;
        bool Locked() => HasIncomingControl(active) || voiceCalls.Any(v => v != active && v.Busy) ||
            (active != null && (!voiceCalls.Contains(active) || active.Revision != revision || active.Devices == null));
        string LockedHint() => T(active != null ? "通话状态已变化，请重新选择设备。" :
            "请在通话授权和被控连接结束后修改设备。");
        using var form = new Form
        {
            Text = T("通话设备"), StartPosition = FormStartPosition.CenterParent, ShowInTaskbar = false, TopMost = owner.TopMost,
            FormBorderStyle = FormBorderStyle.FixedDialog, MinimizeBox = false, MaximizeBox = false,
            Font = Font, Icon = Icon, BackColor = Color.White, ClientSize = new Size(505, 336),
            AutoScaleMode = AutoScaleMode.Dpi
        };
        static ComboBox Picker(string name) => new()
        {
            AccessibleName = T(name), DropDownStyle = ComboBoxStyle.DropDownList, ForeColor = Ink,
            DropDownWidth = 470, MaxDropDownItems = 8
        };
        var input = Picker("麦克风");
        var output = Picker("扬声器");
        var hint = Note("");
        hint.MaximumSize = new Size(450, 0);
        var save = StyledButton(T(active != null ? "立即切换" : "保存"), true);
        var refresh = StyledButton(T("刷新设备"));
        var cancel = StyledButton(T("取消"));
        cancel.DialogResult = DialogResult.Cancel;
        form.CancelButton = cancel;
        var help = T(active != null ? "仅切换本次通话的设备，保留静音状态和下次通话的设置。" :
            "共享模式允许其他应用同时使用麦克风。仅影响 LinkDesk 语音，下次通话生效。");
        void Reload(VoiceDevices selection)
        {
            try
            {
                using var devices = new MMDeviceEnumerator();
                VoiceDevices.Populate(input, VoiceRoutes.Active(devices, DataFlow.Capture), selection.Input);
                VoiceDevices.Populate(output, VoiceRoutes.Active(devices, DataFlow.Render), selection.Output);
                save.Enabled = !Locked();
                hint.Text = save.Enabled ? help : LockedHint();
            }
            catch (Exception)
            {
                save.Enabled = false;
                hint.Text = T("无法列出音频设备，请刷新后重试。");
            }
        }
        VoiceDevices Selection() => new((input.SelectedItem as VoiceDevices.Choice)?.Id ?? "",
            (output.SelectedItem as VoiceDevices.Choice)?.Id ?? "");
        refresh.Click += (_, _) => Reload(Selection());
        form.FormClosing += (_, _) =>
        {
            if (changing && active != null && active.Revision == revision) active.CancelDeviceSwitch();
        };
        save.Click += async (_, _) =>
        {
            if (changing) return;
            if (Locked()) { hint.Text = LockedHint(); return; }
            if (input.SelectedItem is not VoiceDevices.Choice { Available: true } ||
                output.SelectedItem is not VoiceDevices.Choice { Available: true })
            {
                hint.Text = T("原设备已断开，请重新选择");
                return;
            }
            if (active != null)
            {
                changing = true;
                save.Enabled = input.Enabled = output.Enabled = refresh.Enabled = false;
                hint.Text = T("正在切换通话设备…");
                var error = await active.SwitchDevicesAsync(Selection(), revision);
                changing = false;
                if (form.IsDisposed || form.Disposing || !form.Visible) return;
                if (error == null) { form.DialogResult = DialogResult.OK; return; }
                hint.Text = error;
                input.Enabled = output.Enabled = refresh.Enabled = true;
                save.Enabled = !Locked();
                return;
            }
            try { Selection().Save(); form.DialogResult = DialogResult.OK; }
            catch (Exception e) when (e is IOException or UnauthorizedAccessException)
            { hint.Text = T("无法保存通话设备。"); }
        };
        var panel = Stack(Heading(T("麦克风"), 12), Editor(input, 450), Spacer(10),
            Heading(T("扬声器"), 12), Editor(output, 450), Spacer(12), hint, Spacer(5), Row(save, refresh, cancel));
        form.Controls.Add(panel);
        try { Reload(active?.Devices ?? VoiceDevices.Load()); }
        catch (VoiceRouteException e) { Reload(VoiceDevices.Default); hint.Text = e.Message; }
        form.ShowDialog(owner);
    }
}
