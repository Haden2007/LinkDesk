using System.Diagnostics;
using System.Drawing.Imaging;
using System.IO.Pipes;
using System.Runtime.InteropServices;
using System.Text;
using System.Text.Json;

namespace LinkDesk;

internal enum AgentAccess { Observe, Control }

// Only created from the tray by the controller user. No listener on the host or network.
internal sealed partial class AgentSession : IDisposable
{
    private const int SessionMilliseconds = 10 * 60 * 1000;
    private const int FrameMilliseconds = 30 * 1000;
    private sealed record Observation(string Id, Size Dimensions, long Captured);
    private readonly Process target;
    private readonly nint window;
    private readonly CancellationTokenSource lifetime = new(SessionMilliseconds);
    private readonly CancellationToken stop;
    private readonly Task server;
    private readonly long expires;
    private Observation? frame;
    private int disposed;
    private volatile bool ended;
    internal int ProcessId { get; }
    internal bool CanInput { get; }
    internal int SecondsRemaining => ended || stop.IsCancellationRequested ? 0 : (int)Math.Max(0, (expires - Now + 999) / 1000);
    internal bool Active => !stop.IsCancellationRequested && !server.IsCompleted && Valid();
    internal bool MatchesTarget(Process? process) => ReferenceEquals(target, process) && WindowHandle(target) == window;

    private static bool ModifiersHeld() =>
        GetAsyncKeyState(0x11) < 0 || GetAsyncKeyState(0x10) < 0 || GetAsyncKeyState(0x12) < 0 ||
        GetAsyncKeyState(0x5B) < 0 || GetAsyncKeyState(0x5C) < 0;

    internal AgentSession(Process process, AgentAccess access)
    {
        target = process;
        ProcessId = target.Id;
        window = WindowHandle(process);
        CanInput = access == AgentAccess.Control;
        expires = Now + SessionMilliseconds;
        stop = lifetime.Token;
        server = Task.Run(ServeAsync);
    }

    public void Dispose()
    {
        if (Interlocked.Exchange(ref disposed, 1) != 0) return;
        lifetime.Cancel();
        Interlocked.Exchange(ref frame, null);
        _ = server.ContinueWith(_ => lifetime.Dispose(), TaskScheduler.Default);
    }

    private bool Valid()
    {
        if (ended || stop.IsCancellationRequested) return false;
        if (Now < expires && window != 0 && IsWindowVisible(window) && !IsIconic(window))
        {
            GetWindowThreadProcessId(window, out uint id);
            try { if (id == ProcessId && !target.HasExited) return !ended && !stop.IsCancellationRequested; }
            catch (InvalidOperationException) { }
        }
        // Once a target is lost the same grant cannot revive on restore.
        ended = true;
        Interlocked.Exchange(ref frame, null);
        return false;
    }

    // Called by the tray timer as well as the pipe worker. Never invalidate a
    // newer observation which completed while the window state was sampled.
    internal void DiscardStaleFrame()
    {
        var observed = Volatile.Read(ref frame);
        if (observed != null && (Now - observed.Captured >= FrameMilliseconds ||
            GetForegroundWindow() != window || !GetClientRect(window, out var rect) || rect.Size != observed.Dimensions))
            Interlocked.CompareExchange(ref frame, null, observed);
    }

    private async Task ServeAsync()
    {
        string pipeName = $"LinkDesk.Agent.v1.{Environment.ProcessId}";
        using var controller = Process.GetCurrentProcess();
        var controllerSession = controller.SessionId;
        while (Valid())
        {
            try
            {
                using var pipe = new NamedPipeServerStream(pipeName, PipeDirection.InOut, 1,
                    PipeTransmissionMode.Byte, PipeOptions.Asynchronous | PipeOptions.CurrentUserOnly);
                await pipe.WaitForConnectionAsync(stop);
                using var deadline = CancellationTokenSource.CreateLinkedTokenSource(stop);
                deadline.CancelAfter(TimeSpan.FromSeconds(5));
                var ct = deadline.Token;
                if (!GetNamedPipeClientSessionId(pipe.SafePipeHandle, out uint session) ||
                    session != controllerSession) continue;
                var input = new byte[1024];
                int count = 0;
                while (count < input.Length)
                {
                    int n = await pipe.ReadAsync(input.AsMemory(count), ct);
                    if (n == 0) break;
                    count += n;
                    if (input[count-1] == 10) break;
                }
                if (count == 0 || input[count-1] != 10) continue;
                string reply;
                try
                {
                    using var request = JsonDocument.Parse(input.AsMemory(0, count), new() { MaxDepth = 3 });
                    ct.ThrowIfCancellationRequested();
                    reply = Handle(request.RootElement);
                }
                catch (Exception ex) when (ex is JsonException or InvalidOperationException or
                    ExternalException or ArgumentException or FormatException or KeyNotFoundException)
                {
                    reply = Fail("invalid_request");
                }
                if (!Valid()) return;
                await pipe.WriteAsync(Encoding.UTF8.GetBytes(reply + "\n"), ct);
            }
            catch (OperationCanceledException) { if (stop.IsCancellationRequested) return; }
            catch (IOException) { if (!stop.IsCancellationRequested) await Task.Delay(100); }
            catch (UnauthorizedAccessException) { return; }
        }
    }

    private static string Fail(string reason) => JsonSerializer.Serialize(new { ok = false, reason });

    // Resolve coordinates/key mapping first. Recheck the original target just
    // before posting, then keep the matching down/up messages together.
    private string? InputBlocked(Observation observed)
    {
        // Ctrl+click, Shift+arrows or Alt+Tab would do more than was requested.
        if (ModifiersHeld()) return Fail("release_modifiers");
        if (!Valid() || GetForegroundWindow() != window) return Fail("focus_stream");
        if (Now - observed.Captured >= FrameMilliseconds || !GetClientRect(window, out var current) ||
            current.Size != observed.Dimensions) return Fail("observe_again");
        return null;
    }

    private string Handle(JsonElement request)
    {
        string? op = request.GetProperty("op").GetString();
        bool input = op is "click" or "scroll" or "key";
        if (input && !CanInput) return Fail("read_only");
        // Consume a frame before evaluating an input request, even when focus,
        // dimensions, modifiers or the supplied coordinates turn out to be wrong.
        var observed = input || op == "observe" ? Interlocked.Exchange(ref frame, null) : null;
        if (op == "status") DiscardStaleFrame();
        if (!Valid() || !GetClientRect(window, out var rect)) return Fail("closed");
        int w = rect.Right, h = rect.Bottom;
        if (w < 2 || h < 2 || (long)w*h > 16777216 || w > 16384 || h > 16384) return Fail("size");
        string mode = CanInput ? "control" : "observe";
        if (op == "status")
        {
            return JsonSerializer.Serialize(new { ok = true, w, h, foreground = GetForegroundWindow() == window,
                mode, canInput = CanInput, expiresInSeconds = SecondsRemaining });
        }
        if (GetForegroundWindow() != window) return Fail("focus_stream");
        if (op == "observe")
        {
            long captured = Now;
            using var image = new Bitmap(w, h, PixelFormat.Format24bppRgb);
            using (var g = Graphics.FromImage(image))
            {
                var dc = g.GetHdc();
                // Capture only the client surface, never fall back to the local desktop.
                try { if (!PrintWindow(window, dc, 3)) return Fail("capture"); }
                finally { g.ReleaseHdc(dc); }
            }
            bool blank = true;
            for (int y=0; y<h && blank; y+=Math.Max(1,h/64))
                for (int x=0; x<w; x+=Math.Max(1,w/64))
                    if (image.GetPixel(x,y) != image.GetPixel(0,0)) { blank = false; break; }
            if (blank || !Valid() || GetForegroundWindow() != window) return Fail("no_frame");
            using var bytes = new MemoryStream();
            image.Save(bytes, ImageFormat.Png);
            if (!Valid() || GetForegroundWindow() != window || !GetClientRect(window, out var current) ||
                current.Size != rect.Size || Now - captured >= FrameMilliseconds) return Fail("no_frame");
            if (!CanInput)
                return JsonSerializer.Serialize(new { ok = true, w, h, mode, canInput = false, png = bytes.ToArray() });
            var next = new Observation(Guid.NewGuid().ToString("N"), rect.Size, captured);
            Interlocked.Exchange(ref frame, next);
            return JsonSerializer.Serialize(new { ok = true, w, h, mode, canInput = true, frame = next.Id, png = bytes.ToArray() });
        }
        if (!input) return Fail("unsupported");
        if (observed is null || !request.TryGetProperty("frame", out var id) || id.GetString() != observed.Id ||
            Now - observed.Captured >= FrameMilliseconds || observed.Dimensions != rect.Size) return Fail("observe_again");
        bool sent;
        if (op == "key")
        {
            var vk = request.GetProperty("key").GetString() switch
            {
                "Tab" => 9, "Enter" => 13, "Escape" => 27, "Space" => 32,
                "Left" => 37, "Up" => 38, "Right" => 39, "Down" => 40, _ => 0
            };
            if (vk == 0) return Fail("key");
            int scan = ((int)MapVirtualKey((uint)vk, 0) << 16) | 1 | (vk >= 37 ? 1 << 24 : 0);
            if (InputBlocked(observed) is { } rejected) return rejected;
            sent = PostMessage(window, 0x100, vk, scan) && PostMessage(window, 0x101, vk, scan | unchecked((int)0xc0000000));
        }
        else
        {
            int x = request.GetProperty("x").GetInt32(), y = request.GetProperty("y").GetInt32();
            if (x < 0 || y < 0 || x >= w || y >= h) return Fail("bounds");
            var point = new Point(x,y);
            int pos = (y << 16) | x;
            int steps = op == "scroll" ? request.GetProperty("steps").GetInt32() : 0;
            if (op == "scroll" && (steps is < -5 or 0 or > 5 || !ClientToScreen(window, ref point)))
                return Fail("scroll");
            if (InputBlocked(observed) is { } rejected) return rejected;
            if (op == "scroll")
                sent = PostMessage(window, 0x200, 0, pos) &&
                    PostMessage(window, 0x20A, (steps * 120) << 16, (point.Y << 16) | (point.X & 65535));
            else
                sent = PostMessage(window, 0x200, 0, pos) &&
                    PostMessage(window, 0x201, 1, pos) && PostMessage(window, 0x202, 0, pos);
        }
        return sent ? "{\"ok\":true,\"queued\":true}" : Fail("input");
    }

    [DllImport("kernel32.dll")] private static extern bool GetNamedPipeClientSessionId(Microsoft.Win32.SafeHandles.SafePipeHandle pipe, out uint session);
}
