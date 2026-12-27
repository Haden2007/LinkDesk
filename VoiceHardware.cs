using System.Diagnostics;
using NAudio.CoreAudioApi;
using NAudio.Wave;
using static LinkDesk.UiText;

namespace LinkDesk;

internal enum VoiceMode { None, Talk, Microphone }

// Only explicitly localized routing notices are suitable for display.
// Do not expose raw driver exceptions in the invitation window.
internal sealed class VoiceRouteException(string notice) : InvalidOperationException(notice);

internal interface IVoiceHardware : IDisposable
{
    string Route { get; }
    bool HasMicrophone { get; }
    VoiceDevices Devices { get; }
    Task Ready { get; }
    void Start(Action<byte[]> send, Action failed, bool startMuted = false);
    void SetMuted(bool muted);
    void Enqueue(byte[] frame);
}

internal sealed record VoiceEndpoint(string Id, string Device, string Label, string Controller = "");

internal static class VoiceRoutes
{
    // Only paired, known cable drivers. In particular, never treat "Steam
    // Streaming Speakers" or a default physical speaker as a microphone.
    private static readonly string[] Cables = ["Steam Streaming Microphone", "VB-Audio Virtual Cable",
        "VB-Audio Cable A", "VB-Audio Cable B", "VB-Audio Cable C", "VB-Audio Cable D"];

    private static bool Matches(VoiceEndpoint endpoint, string driver) =>
        string.Equals(endpoint.Device, driver, StringComparison.OrdinalIgnoreCase);

    // FriendlyName is user-editable. A label suffix can never authorize
    // playback. Match the driver and the same software controller on both
    // flows, and reject missing or ambiguous endpoint identities.
    private static bool Paired(VoiceEndpoint output, VoiceEndpoint input, string driver)
    {
        if (string.IsNullOrWhiteSpace(output.Id) || string.IsNullOrWhiteSpace(input.Id) ||
            output.Id.Equals(input.Id, StringComparison.OrdinalIgnoreCase) ||
            string.IsNullOrWhiteSpace(output.Controller) ||
            !output.Controller.Equals(input.Controller, StringComparison.OrdinalIgnoreCase))
            return false;

        string path = output.Controller;
        // Windows can prefix the device instance with an endpoint index.
        if (path.StartsWith('{'))
        {
            int end = path.IndexOf("}.", StringComparison.Ordinal);
            if (end < 2 || !uint.TryParse(path.AsSpan(1, end - 1), out _)) return false;
            path = path[(end + 2)..];
        }
        var parts = path.Split('\\');
        return parts.Length == 3 && parts[0].Equals("ROOT", StringComparison.OrdinalIgnoreCase) &&
            !string.IsNullOrWhiteSpace(parts[1]) && !string.IsNullOrWhiteSpace(parts[2]) &&
            (driver != "Steam Streaming Microphone" ||
                parts[1].Equals("STEAMSTREAMINGMICROPHONE", StringComparison.OrdinalIgnoreCase));
    }

    public static (VoiceEndpoint Output, VoiceEndpoint Input)? Cable(
        IReadOnlyList<VoiceEndpoint> outputs, IReadOnlyList<VoiceEndpoint> inputs)
    {
        foreach (var driver in Cables)
        {
            var render = outputs.Where(e => Matches(e, driver)).ToArray();
            var capture = inputs.Where(e => Matches(e, driver)).ToArray();
            if (render.Length == 1 && capture.Length == 1 && Paired(render[0], capture[0], driver))
                return (render[0], capture[0]);
        }
        return null;
    }

    // For rejecting virtual default devices during a call, a virtual-looking
    // label is also enough to refuse. It still cannot select an output.
    public static bool IsVirtual(VoiceEndpoint endpoint) =>
        Cables.Any(driver => Matches(endpoint, driver) ||
            endpoint.Label.EndsWith("(" + driver + ")", StringComparison.OrdinalIgnoreCase)) ||
        Matches(endpoint, "Steam Streaming Speakers") ||
        endpoint.Label.EndsWith("(Steam Streaming Speakers)", StringComparison.OrdinalIgnoreCase);

    public static VoiceEndpoint Describe(MMDevice endpoint)
    {
        var device = endpoint.DeviceFriendlyName ?? "";
        string? controller = null;
        if (Cables.Contains(device, StringComparer.OrdinalIgnoreCase))
        {
            var key = PropertyKeys.PKEY_Device_ControllerDeviceId;
            var properties = endpoint.Properties;
            if (properties.Contains(key)) controller = properties[key].Value as string;
        }
        return new(endpoint.ID, device, endpoint.FriendlyName ?? "", controller ?? "");
    }

    public static List<VoiceEndpoint> Active(MMDeviceEnumerator devices, DataFlow flow)
    {
        var active = new List<VoiceEndpoint>();
        foreach (var endpoint in devices.EnumerateAudioEndPoints(flow, DeviceState.Active))
        {
            using (endpoint) active.Add(Describe(endpoint));
        }
        return active;
    }
}

// WASAPI event buffers can straddle a 20 ms boundary. Never send an
// incomplete frame or retain a capture callback's memory.
internal sealed class VoiceCaptureFrames
{
    public const int Size = 640;
    private byte[] frame = new byte[Size];
    private int offset;

    public void Push(ReadOnlySpan<byte> source, Action<byte[]> send)
    {
        while (!source.IsEmpty)
        {
            var count = Math.Min(Size - offset, source.Length);
            source[..count].CopyTo(frame.AsSpan(offset));
            offset += count;
            source = source[count..];
            if (offset != Size) continue;
            var complete = frame;
            frame = new byte[Size];
            offset = 0;
            send(complete);
        }
    }

    public void Reset()
    {
        Array.Clear(frame);
        offset = 0;
    }
}

// One provider per call. Match the render callback's requested byte count
// without blocking the capture thread on a late network packet.
internal sealed class VoicePlayout : IWaveProvider
{
    private readonly Queue<(byte[] Data, long At)> frames = new();
    private readonly TaskCompletionSource started = new(TaskCreationOptions.RunContinuationsAsynchronously);
    public Task Started => started.Task;
    private int offset;
    public WaveFormat WaveFormat { get; } = new(16000, 16, 1);

    public void Enqueue(byte[] frame)
    {
        if (frame.Length != VoiceCaptureFrames.Size) return;
        lock (frames)
        {
            while (frames.Count >= 3) Drop();
            frames.Enqueue((frame, Stopwatch.GetTimestamp()));
        }
    }

    private void Drop()
    {
        Array.Clear(frames.Dequeue().Data);
        offset = 0;
    }

    public void Reset()
    {
        lock (frames) while (frames.Count != 0) Drop();
    }

    public int Read(byte[] buffer, int destOffset, int count)
    {
        if (count > 0 && !started.Task.IsCompleted) started.TrySetResult();
        var dest = buffer.AsSpan(destOffset, count);
        lock (frames)
        {
            while (!dest.IsEmpty && frames.TryPeek(out var packet))
            {
                if (Stopwatch.GetElapsedTime(packet.At).TotalMilliseconds > 100)
                {
                    Drop();
                    continue;
                }
                var n = Math.Min(packet.Data.Length - offset, dest.Length);
                packet.Data.AsSpan(offset, n).CopyTo(dest);
                offset += n;
                dest = dest[n..];
                if (offset == packet.Data.Length) Drop();
            }
        }
        dest.Clear();
        return count;
    }
}

internal sealed class VoiceHardware : IVoiceHardware
{
    private MMDevice? input, output;
    private string? virtualInputId;
    private WasapiCapture? capture;
    private WasapiOut? renderer;
    private readonly VoiceCaptureFrames frames = new();
    private readonly VoicePlayout playout = new();
    private readonly TaskCompletionSource captured = new(TaskCreationOptions.RunContinuationsAsynchronously);
    private Action<byte[]>? sendFrame;
    private Action? failed;
    private volatile bool closed;
    private volatile bool muted = true;
    public string Route { get; private set; } = "";
    public bool HasMicrophone => input != null;
    public VoiceDevices Devices { get; private set; } = VoiceDevices.Default;
    public Task Ready => Task.WhenAll(output == null ? Task.CompletedTask : playout.Started,
        muted ? Task.CompletedTask : captured.Task);

    // Opening a route enumerates endpoints only. Actual capture and rendering
    // start after the direct peer has completed its call handshake.
    public static IVoiceHardware Prepare(VoiceMode mode, bool host) => Prepare(mode, host, null);
    public static IVoiceHardware PrepareCall(VoiceDevices devices) => Prepare(VoiceMode.Talk, false, devices);

    private static IVoiceHardware Prepare(VoiceMode mode, bool host, VoiceDevices? selection)
    {
        var hardware = new VoiceHardware();
        try
        {
            using var devices = new MMDeviceEnumerator();
            if (mode == VoiceMode.Microphone && host)
            {
                var pair = VoiceRoutes.Cable(VoiceRoutes.Active(devices, DataFlow.Render),
                    VoiceRoutes.Active(devices, DataFlow.Capture)) ??
                    throw new VoiceRouteException(T("未找到可用的虚拟麦克风。请检查 Steam Streaming Microphone 或 VB-CABLE。"));
                hardware.output = devices.GetDevice(pair.Output.Id);
                hardware.virtualInputId = pair.Input.Id;
                hardware.Route = F("请在会议软件中选择「{0}」。", pair.Input.Label);
            }
            else if (mode is VoiceMode.Talk or VoiceMode.Microphone)
            {
                var selected = hardware.Devices = selection ?? VoiceDevices.Load();
                hardware.input = VoiceDevices.Open(devices, DataFlow.Capture, selected.Input);
                hardware.Route = F("本机输入 · {0}", hardware.input.FriendlyName);
                if (mode == VoiceMode.Talk)
                {
                    hardware.output = VoiceDevices.Open(devices, DataFlow.Render, selected.Output);
                    hardware.Route += Environment.NewLine + F("本机输出 · {0}", hardware.output.FriendlyName);
                }
            }
            else throw new ArgumentOutOfRangeException(nameof(mode));
            return hardware;
        }
        catch
        {
            hardware.Dispose();
            throw;
        }
    }

    public void Start(Action<byte[]> send, Action onFailure, bool startMuted = false)
    {
        ObjectDisposedException.ThrowIf(closed, this);
        sendFrame = send;
        failed = onFailure;
        if (output != null)
        {
            // A device can disappear while the peer acknowledges the offer.
            // Check the same pinned cable again without picking a replacement.
            if (virtualInputId != null)
            {
                using var devices = new MMDeviceEnumerator();
                using var paired = devices.GetDevice(virtualInputId);
                if (output.State != DeviceState.Active || paired.State != DeviceState.Active ||
                    output.DataFlow != DataFlow.Render || paired.DataFlow != DataFlow.Capture ||
                    VoiceRoutes.Cable([VoiceRoutes.Describe(output)], [VoiceRoutes.Describe(paired)]) == null)
                    throw new VoiceRouteException(T("未找到可用的虚拟麦克风。请检查 Steam Streaming Microphone 或 VB-CABLE。"));
            }
            renderer = new WasapiOut(output, AudioClientShareMode.Shared, true, 40);
            renderer.PlaybackStopped += OutputStopped;
            renderer.Init(playout);
            renderer.Play();
        }
        if (input != null && !startMuted) SetMuted(false);
    }

    public void Enqueue(byte[] frame)
    {
        if (!closed && output != null) playout.Enqueue(frame);
    }

    public void SetMuted(bool value)
    {
        ObjectDisposedException.ThrowIf(closed, this);
        if (input == null || value == muted) return;
        if (value)
        {
            StopCapture();
            return;
        }
        capture = new WasapiCapture(input, true, 20)
        {
            ShareMode = AudioClientShareMode.Shared,
            WaveFormat = new WaveFormat(16000, 16, 1)
        };
        capture.DataAvailable += Data;
        capture.RecordingStopped += InputStopped;
        muted = false;
        capture.StartRecording();
    }

    private void Data(object? sender, WaveInEventArgs e)
    {
        if (closed || muted || sender != capture || sendFrame is not { } send) return;
        if (e.BytesRecorded > 0 && !captured.Task.IsCompleted) captured.TrySetResult();
        frames.Push(e.Buffer.AsSpan(0, e.BytesRecorded), send);
    }

    private void InputStopped(object? sender, StoppedEventArgs e)
    {
        if (!closed && !muted && sender == capture) failed?.Invoke();
    }

    private void OutputStopped(object? sender, StoppedEventArgs e)
    {
        if (!closed && sender == renderer) failed?.Invoke();
    }

    private void StopCapture()
    {
        muted = true;
        if (capture != null)
        {
            capture.DataAvailable -= Data;
            capture.RecordingStopped -= InputStopped;
            var old = capture;
            capture = null;
            old.Dispose();
        }
        frames.Reset();
    }

    public void Dispose()
    {
        if (closed) return;
        closed = true;
        sendFrame = null;
        failed = null;
        try { StopCapture(); }
        finally
        {
            try
            {
                if (renderer != null)
                {
                    renderer.PlaybackStopped -= OutputStopped;
                    renderer.Dispose();
                    renderer = null;
                }
            }
            finally
            {
                playout.Reset();
                input?.Dispose();
                output?.Dispose();
                input = output = null;
            }
        }
    }
}
