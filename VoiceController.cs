using System.Globalization;
using static LinkDesk.UiText;

namespace LinkDesk;

internal enum VoiceStage { Off, Arming, Armed, Calling, Active, Muted }

// Control events run on the UI thread. PCM is handled only by the capture
// callback and the helper reader and does not invalidate any window.
internal sealed class VoiceController : IDisposable
{
    private readonly bool host;
    private readonly Func<string, Task> send;
    private readonly Action refresh;
    private readonly Func<VoiceMode, bool, IVoiceHardware> prepare;
    private readonly Func<VoiceDevices, IVoiceHardware> prepareCall;
    private readonly SynchronizationContext ui;
    private readonly TimeProvider clock;
    private readonly Func<bool>? conflictingHost;
    private volatile IVoiceHardware? hardware;
    private volatile string? call;
    private volatile bool disposed;
    private volatile VoiceStage stage;
    private volatile VoiceMode mode;
    private int writing;
    private long started;
    private int revision;
    private int lastOffer;
    private bool connected;
    private bool pairedAllowed;
    private bool proofRequested;
    private bool hostStopped;
    public string? Profile { private get; set; }
    private long? confirmUnmuteAt;
    private sealed class DeviceChange(IVoiceHardware candidate)
    {
        public readonly IVoiceHardware Candidate = candidate;
        public readonly TaskCompletionSource Stopped = new(TaskCreationOptions.RunContinuationsAsynchronously);
    }
    private DeviceChange? switching;

    public VoiceStage Stage { get => stage; private set => stage = value; }
    public VoiceMode Mode { get => mode; private set => mode = value; }
    public string Notice { get; private set; } = "";
    public bool Busy => Stage != VoiceStage.Off;
    public bool Live => Stage is VoiceStage.Active or VoiceStage.Muted;
    public bool CanMute => Live && hardware?.HasMicrophone == true;
    public bool ConfirmingUnmute => host && Stage == VoiceStage.Muted && confirmUnmuteAt.HasValue;
    public bool CanStart => !disposed && !Busy && (host ? !connected : connected);
    public bool TalkOnly { get; }
    public bool CanStartMicrophone => !TalkOnly && CanStart;
    public int Revision => revision;
    public VoiceDevices? Devices => Live && Mode == VoiceMode.Talk ? hardware?.Devices : null;
    public string Label => Mode == VoiceMode.Talk ? T("语音通话") : T("远程麦克风");

    public VoiceController(bool host, Func<string, Task> send, Action refresh,
        Func<VoiceMode, bool, IVoiceHardware>? prepare = null, TimeProvider? clock = null,
        Func<bool>? conflictingHost = null, bool talkOnly = false,
        Func<VoiceDevices, IVoiceHardware>? prepareCall = null)
    {
        this.host = host;
        this.send = send;
        this.refresh = refresh;
        this.prepare = prepare ?? VoiceHardware.Prepare;
        this.prepareCall = prepareCall ?? VoiceHardware.PrepareCall;
        TalkOnly = talkOnly;
        this.clock = clock ?? TimeProvider.System;
        this.conflictingHost = conflictingHost;
        ui = SynchronizationContext.Current ?? new SynchronizationContext();
    }

    public void Connected(bool isConnected)
    {
        if (disposed || connected == isConnected) return;
        connected = isConnected;
        hostStopped = false;
        if (!isConnected && Busy) Finish(T("连接已断开，语音授权已清除。"), true);
        else refresh();
    }

    public void SetPairedAccess(bool enabled)
    {
        if (disposed || !host || (enabled && (connected || conflictingHost?.Invoke() == true))) return;
        pairedAllowed = enabled;
        if (!enabled && Busy) HangUp();
        _ = CommandAsync(enabled ? "paired:1" : "paired:0");
    }

    private async Task ProveAsync(string id, byte[] challenge)
    {
        var profile = Profile;
        var generation = revision;
        var signature = await Task.Run(() => VoicePairing.Sign(profile, challenge));
        if (generation == revision && !disposed && connected && Stage == VoiceStage.Calling &&
            call == id && conflictingHost?.Invoke() != true)
            await CommandAsync("proof:" + id + ":" + signature);
    }

    // Each helper only knows about its own connection. An incoming controller
    // must not enable the microphone in a separate outgoing LinkDesk window.
    internal static bool HasOtherHost(IEnumerable<VoiceController> sessions, VoiceController? current,
        bool independentReceiver) => independentReceiver || sessions.Any(other =>
            other != current && other.host && other.connected && !other.disposed);

    public void Start(VoiceMode mode)
    {
        if (!CanStart || mode is not (VoiceMode.Talk or VoiceMode.Microphone) ||
            (TalkOnly && mode != VoiceMode.Talk)) return;
        if (conflictingHost?.Invoke() == true)
        {
            Notice = T("本机正在接受其他远程连接，已阻止语音。");
            refresh();
            return;
        }
        revision++;
        Mode = mode;
        Stage = host ? VoiceStage.Arming : VoiceStage.Calling;
        started = clock.GetTimestamp();
        Notice = host ? T("正在准备一次性授权…") : T("正在请求语音连接…");
        refresh();
        _ = CommandAsync(host ? "arm:" + (int)mode : "dial:" + (int)mode);
    }

    private async Task CommandAsync(string data)
    {
        int generation = revision;
        try { await send("voice " + data); }
        catch (Exception e) when (e is IOException or InvalidOperationException or OperationCanceledException)
        {
            if (!disposed && generation == revision && Busy) Finish(T("语音通道已关闭。"), false);
        }
    }

    public void CheckTimeout()
    {
        if (disposed || !Busy) return;
        if (conflictingHost?.Invoke() == true)
        {
            Finish(T("本机正在接受其他远程连接，已阻止语音。"), true);
            return;
        }
        if (Live)
        {
            if (confirmUnmuteAt is long since && clock.GetElapsedTime(since) >= TimeSpan.FromSeconds(8))
            {
                confirmUnmuteAt = null;
                refresh();
            }
            return;
        }
        var elapsed = clock.GetElapsedTime(started);
        if (Stage == VoiceStage.Armed)
        {
            if (elapsed >= TimeSpan.FromMinutes(5)) Finish(T("语音授权已过期。"), true);
        }
        else if (elapsed >= TimeSpan.FromSeconds(10)) Finish(T("语音连接超时。"), true);
    }

    public bool Handle(string? state, string? value)
    {
        if (state?.StartsWith("voice", StringComparison.Ordinal) != true) return false;
        if (disposed) return true;
        // A late helper reply may run before the first UI timer tick after
        // a busy window or sleep. It must not revive an expired grant.
        CheckTimeout();
        if (state == "voiceChallenge")
        {
            if (!host && connected && Stage == VoiceStage.Calling && !proofRequested &&
                call != null && value != null && value.Length == call.Length + 45 &&
                value.StartsWith(call + ":", StringComparison.Ordinal))
            {
                byte[] challenge = new byte[32];
                if (Convert.TryFromBase64Chars(value.AsSpan(call.Length + 1), challenge, out int count) && count == 32)
                {
                    proofRequested = true;
                    _ = ProveAsync(call, challenge);
                }
            }
            return true;
        }
        if (state == "voiceArmed")
        {
            if (host && Stage == VoiceStage.Arming)
            {
                if (value != ((int)Mode).ToString(CultureInfo.InvariantCulture))
                {
                    Finish(T("请在设备连接前允许一次语音。"), true);
                    return true;
                }
                Stage = VoiceStage.Armed;
                Notice = F("已允许一次{0}，仅对 5 分钟内的下一次连接有效。", Label);
                refresh();
            }
            return true;
        }
        // The helper emits two canonical decimal integers. Do not echo
        // non-canonical IDs (including trailing NULs accepted by TryParse)
        // back into a command or let them authorize an audio route.
        if (value == null || value.Length is < 3 or > 21) return true;
        var parts = value.Split(':', 2);
        if (parts.Length != 2 || !int.TryParse(parts[0], NumberStyles.None, CultureInfo.InvariantCulture, out int id) ||
            parts[0] != id.ToString(CultureInfo.InvariantCulture) ||
            !int.TryParse(parts[1], NumberStyles.None, CultureInfo.InvariantCulture, out var code) ||
            parts[1] != code.ToString(CultureInfo.InvariantCulture)) return true;
        if (state == "voiceEnded")
        {
            if (parts[0] == call || (id == 0 && Stage == VoiceStage.Calling && call == null))
                Finish(code switch
                {
                    3 => T("未获语音授权。已配对设备请重新连接，或请对方在连接前允许一次。"),
                    4 => T("语音未连接。请检查两端版本和网络。"),
                    5 => T("另一通话正在使用此连接。"),
                    6 => T("对方的音频设备不可用。"),
                    _ => T("语音已结束。")
                }, false);
            return true;
        }
        if (id == 0 || state is not ("voiceOffer" or "voicePairedOffer" or "voiceReady")) return true;
        if (call == parts[0] && code == (int)Mode && (Live || state is "voiceOffer" or "voicePairedOffer")) return true;
        if (state is "voiceOffer" or "voicePairedOffer")
        {
            // The private helper numbers offers monotonically for its whole
            // lifetime. An old offer must not consume a later authorization.
            if (id <= lastOffer) return true;
            lastOffer = id;
            // Only the local helper emits this event after checking the
            // paired client's signature for this exact connection and call.
            bool paired = state == "voicePairedOffer";
            bool expected = connected && call == null && (paired
                ? host && pairedAllowed && !hostStopped && !Busy && conflictingHost?.Invoke() != true &&
                    (code == (int)VoiceMode.Talk || (!TalkOnly && code == (int)VoiceMode.Microphone))
                : code == (int)Mode && (host ? Stage == VoiceStage.Armed : Stage == VoiceStage.Calling));
            if (!expected)
            {
                _ = CommandAsync("stop:" + parts[0]);
                return true;
            }
            if (paired)
            {
                revision++;
                Mode = (VoiceMode)code;
            }
            call = parts[0];
            proofRequested = false;
            Stage = VoiceStage.Calling;
            started = clock.GetTimestamp();
            try
            {
                var endpoint = prepare(Mode, host);
                if (disposed || call != parts[0] || !connected)
                {
                    endpoint.Dispose();
                    return true;
                }
                hardware = endpoint;
                if (endpoint.HasMicrophone != (!host || Mode == VoiceMode.Talk))
                    throw new InvalidOperationException(T("音频设备不可用，请检查所选通话设备。"));
                CheckTimeout();
                if (call != parts[0] || !ReferenceEquals(hardware, endpoint)) return true;
                Notice = T("正在连接语音…");
                if (host) _ = CommandAsync("accept:" + call);
                refresh();
            }
            catch (Exception e)
            {
                _ = CommandAsync((host ? "unavailable:" : "stop:") + parts[0]);
                Finish(e is VoiceRouteException ? e.Message : T("音频设备不可用，请检查所选通话设备。"), false);
            }
            return true;
        }
        if (Stage != VoiceStage.Calling || call != parts[0] || (int)Mode != code ||
            hardware is not { } device || !connected)
        {
            _ = CommandAsync("stop:" + parts[0]);
            return true;
        }
        try
        {
            string token = parts[0];
            device.Start(data => Capture(token, device, data), () => DeviceFailed(token, device));
            // A driver may signal a failure during Start. Never overwrite a
            // synchronous shutdown or a concurrent revocation with Active.
            CheckTimeout();
            if (disposed || !connected || call != token || !ReferenceEquals(hardware, device)) return true;
            Stage = VoiceStage.Active;
            Notice = device.Route;
            refresh();
        }
        catch { Finish(T("无法启动音频设备。请检查麦克风权限、通话设备及其他应用的独占设置。"), true); }
        return true;
    }

    // The stream callback cannot block behind clipboard requests or an
    // overloaded pipe. Keep at most one outstanding write.
    private async void Capture(string id, IVoiceHardware source, byte[] frame)
    {
        if (disposed || Stage != VoiceStage.Active || call != id || !ReferenceEquals(hardware, source) ||
            (host && Mode == VoiceMode.Microphone) || !source.HasMicrophone ||
            frame.Length != VoiceCaptureFrames.Size || Interlocked.Exchange(ref writing, 1) != 0) return;
        try
        {
            string encoded = Convert.ToBase64String(frame);
            if (!disposed && Stage == VoiceStage.Active && call == id && ReferenceEquals(hardware, source))
                await send("voice data:" + id + ":" + encoded).ConfigureAwait(false);
        }
        catch { DeviceFailed(id, source); }
        finally { Volatile.Write(ref writing, 0); }
    }

    private void DeviceFailed(string id, IVoiceHardware source)
    {
        if (disposed) return;
        try
        {
            ui.Post(_ =>
            {
                if (!disposed && call == id && ReferenceEquals(hardware, source))
                    Finish(T("音频设备已断开，语音已结束。"), true);
            }, null);
        }
        catch (Exception error) when (error is InvalidOperationException or
            System.ComponentModel.InvalidAsynchronousStateException) { /* UI is already closing. */ }
    }

    public void Receive(string? value)
    {
        if (disposed || string.IsNullOrEmpty(value) || !Live || (!host && Mode == VoiceMode.Microphone) ||
            hardware is not { } device || call is not { } token) return;
        var colon = value.IndexOf(':');
        if (colon != token.Length || !value.AsSpan(0, colon).SequenceEqual(token) ||
            value.Length - colon - 1 != 4 * ((VoiceCaptureFrames.Size + 2) / 3)) return;
        byte[] data = new byte[VoiceCaptureFrames.Size];
        if (!Convert.TryFromBase64Chars(value.AsSpan(colon + 1), data, out var count) || count != data.Length ||
            disposed || !Live || call != token || !ReferenceEquals(hardware, device)) return;
        try { device.Enqueue(data); }
        catch (Exception error) when (error is InvalidOperationException or IOException or
            System.Runtime.InteropServices.ExternalException) { DeviceFailed(token, device); }
    }

    // Keep the old route in service until the new renderer and, if unmuted,
    // capture have both produced callbacks. Only the committed instance can
    // forward PCM. A switch never sends a dial, grant or unmute command.
    public async Task<string?> SwitchDevicesAsync(VoiceDevices selection, int expectedRevision)
    {
        CheckTimeout();
        const string interrupted = "通话状态已变化，请重新选择设备。";
        const string failed = "无法切换设备，已保留原通话设备。";
        if (expectedRevision != revision || !connected || disposed || !Live || Mode != VoiceMode.Talk ||
            switching != null || hardware is not { } previous || call is not { } id) return T(interrupted);
        var muted = Stage == VoiceStage.Muted;
        DeviceChange? pending = null;
        try
        {
            var next = prepareCall(selection);
            if (ReferenceEquals(previous, next)) return T(failed);
            if (expectedRevision != revision || !ReferenceEquals(hardware, previous) || switching != null ||
                muted != (Stage == VoiceStage.Muted))
            {
                Release(next);
                return T(interrupted);
            }
            switching = pending = new DeviceChange(next);
            if (!next.HasMicrophone || next.Devices != selection) return T(failed);
            var route = next.Route;
            next.Start(data => Capture(id, next, data), () =>
            {
                pending.Stopped.TrySetResult();
                DeviceFailed(id, next);
            }, startMuted: muted);
            var ready = next.Ready;
            await Task.WhenAny(ready, pending.Stopped.Task).WaitAsync(TimeSpan.FromSeconds(3));
            CheckTimeout();
            if (!ReferenceEquals(switching, pending) || expectedRevision != revision ||
                !ReferenceEquals(previous, hardware) || muted != (Stage == VoiceStage.Muted))
                return T(interrupted);
            if (pending.Stopped.Task.IsCompleted) return T(failed);
            await ready;
            switching = null;
            hardware = next;
            confirmUnmuteAt = null;
            Notice = route;
            Release(previous);
        }
        catch (VoiceRouteException error) { return error.Message; }
        catch (Exception) { return T(failed); }
        finally
        {
            if (pending != null && ReferenceEquals(switching, pending)) CancelDeviceSwitch();
        }
        refresh();
        return null;
    }

    public void CancelDeviceSwitch()
    {
        if (switching is not { } pending) return;
        switching = null;
        pending.Stopped.TrySetResult();
        Release(pending.Candidate);
    }

    private static void Release(IVoiceHardware? device)
    {
        try { device?.Dispose(); }
        catch (Exception) { /* A USB device may have already disappeared. */ }
    }

    public void ToggleMute()
    {
        CheckTimeout();
        if (!CanMute) return;
        if (host && Stage == VoiceStage.Muted)
        {
            // The invitation and indicator are on the same desktop the peer
            // sees. A second click at the original location cancels the prompt
            // instead of opening the mic. This does not prove physical presence.
            confirmUnmuteAt = confirmUnmuteAt.HasValue ? null : clock.GetTimestamp();
            refresh();
            return;
        }
        SetMuted(Stage != VoiceStage.Muted);
    }

    public void ConfirmUnmute()
    {
        CheckTimeout();
        if (!ConfirmingUnmute || !CanMute) return;
        SetMuted(false);
    }

    private void SetMuted(bool muted)
    {
        if (hardware is not { } device) return;
        confirmUnmuteAt = null;
        try
        {
            // Reject callbacks already in flight before releasing capture.
            if (muted) Stage = VoiceStage.Muted;
            CancelDeviceSwitch();
            device.SetMuted(muted);
            if (disposed || !connected || !ReferenceEquals(hardware, device)) return;
            Stage = muted ? VoiceStage.Muted : VoiceStage.Active;
            refresh();
        }
        catch { Finish(T("无法切换麦克风，语音已结束。"), true); }
    }

    public void HangUp()
    {
        if (!disposed && Busy)
        {
            if (host && connected) hostStopped = true;
            Finish(T("语音已结束。"), true);
        }
    }

    private void Finish(string message, bool cancel)
    {
        revision++;
        call = null;
        confirmUnmuteAt = null;
        var old = hardware;
        hardware = null;
        Mode = VoiceMode.None;
        Stage = VoiceStage.Off;
        Notice = message;
        if (cancel) _ = CommandAsync("clear:0");
        CancelDeviceSwitch();
        Release(old);
        if (!disposed) refresh();
    }

    public void Dispose()
    {
        if (disposed) return;
        disposed = true;
        Finish("", false);
    }
}
