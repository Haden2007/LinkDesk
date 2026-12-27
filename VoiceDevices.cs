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
    private void ShowVoiceDevices(Form owner)
    {
        bool Locked() => HasIncomingControl() || voiceCalls.Any(v => v.Busy);
        using var form = new Form
        {
            Text = T("通话设备"), StartPosition = FormStartPosition.CenterParent, ShowInTaskbar = false,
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
        var save = StyledButton(T("保存"), true);
        var refresh = StyledButton(T("刷新设备"));
        var cancel = StyledButton(T("取消"));
        cancel.DialogResult = DialogResult.Cancel;
        form.CancelButton = cancel;
        const string help = "共享模式允许其他应用同时使用麦克风。仅影响 LinkDesk 语音，下次通话生效。";
        void Reload(VoiceDevices selection)
        {
            try
            {
                using var devices = new MMDeviceEnumerator();
                VoiceDevices.Populate(input, VoiceRoutes.Active(devices, DataFlow.Capture), selection.Input);
                VoiceDevices.Populate(output, VoiceRoutes.Active(devices, DataFlow.Render), selection.Output);
                save.Enabled = !Locked();
                hint.Text = T(save.Enabled ? help : "请在通话授权和被控连接结束后修改设备。");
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
        save.Click += (_, _) =>
        {
            if (Locked()) { hint.Text = T("请在通话授权和被控连接结束后修改设备。"); return; }
            if (input.SelectedItem is not VoiceDevices.Choice { Available: true } ||
                output.SelectedItem is not VoiceDevices.Choice { Available: true })
            {
                hint.Text = T("原设备已断开，请重新选择");
                return;
            }
            try { Selection().Save(); form.DialogResult = DialogResult.OK; }
            catch (Exception e) when (e is IOException or UnauthorizedAccessException)
            { hint.Text = T("无法保存通话设备。"); }
        };
        var panel = Stack(Heading(T("麦克风"), 12), Editor(input, 450), Spacer(10),
            Heading(T("扬声器"), 12), Editor(output, 450), Spacer(12), hint, Spacer(5), Row(save, refresh, cancel));
        form.Controls.Add(panel);
        try { Reload(VoiceDevices.Load()); }
        catch (VoiceRouteException e) { Reload(VoiceDevices.Default); hint.Text = e.Message; }
        form.ShowDialog(owner);
    }
}
