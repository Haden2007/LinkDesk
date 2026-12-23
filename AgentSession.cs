using System.Diagnostics;
using System.Drawing.Imaging;
using System.IO.Pipes;
using System.Runtime.InteropServices;
using System.Text;
using System.Text.Json;

namespace LinkDesk;

// Only created from the tray by the controller user. No listener on the host or network.
internal sealed class AgentSession : IDisposable
{
    private readonly Process target;
    private readonly nint window;
    private readonly CancellationTokenSource lifetime = new(TimeSpan.FromMinutes(10));
    private readonly CancellationToken stop;
    private readonly Task server;
    private string? frame;
    private Size dimensions;
    private long captured;
    internal int ProcessId { get; }
    internal bool Active => !stop.IsCancellationRequested && !server.IsCompleted && Valid();

    internal AgentSession(Process process)
    {
        target = process;
        ProcessId = target.Id;
        window = target.MainWindowHandle;
        stop = lifetime.Token;
        server = Task.Run(ServeAsync);
    }

    public void Dispose()
    {
        lifetime.Cancel();
        _ = server.ContinueWith(_ => lifetime.Dispose(), TaskScheduler.Default);
    }

    private bool Valid()
    {
        if (stop.IsCancellationRequested || window == 0 || !IsWindowVisible(window) || IsIconic(window)) return false;
        GetWindowThreadProcessId(window, out uint id);
        try { return id == ProcessId && !target.HasExited; }
        catch (InvalidOperationException) { return false; }
    }

    private async Task ServeAsync()
    {
        string pipeName = $"LinkDesk.Agent.v1.{Environment.ProcessId}";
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
                    session != Process.GetCurrentProcess().SessionId) continue;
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
    private string Handle(JsonElement request)
    {
        if (!Valid() || !GetClientRect(window, out var rect)) return Fail("closed");
        int w = rect.Right, h = rect.Bottom;
        if (w < 2 || h < 2 || (long)w*h > 16777216 || w > 16384 || h > 16384) return Fail("size");
        string? op = request.GetProperty("op").GetString();
        if (op == "status") return JsonSerializer.Serialize(new { ok = true, w, h, foreground = GetForegroundWindow() == window });
        if (GetForegroundWindow() != window) return Fail("focus_stream");
        if (op == "observe")
        {
            frame = null;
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
            dimensions = new Size(w,h);
            captured = Environment.TickCount64;
            frame = Guid.NewGuid().ToString("N");
            return JsonSerializer.Serialize(new { ok = true, w, h, frame, png = bytes.ToArray() });
        }
        if (op is not ("click" or "scroll" or "key")) return Fail("unsupported");
        if (frame is null || request.GetProperty("frame").GetString() != frame ||
            Environment.TickCount64 - captured > 30000 || dimensions != new Size(w,h)) return Fail("observe_again");
        frame = null;
        if (!Valid() || GetForegroundWindow() != window) return Fail("focus_stream");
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
            sent = PostMessage(window, 0x100, vk, scan) && PostMessage(window, 0x101, vk, scan | unchecked((int)0xc0000000));
        }
        else
        {
            int x = request.GetProperty("x").GetInt32(), y = request.GetProperty("y").GetInt32();
            if (x < 0 || y < 0 || x >= w || y >= h) return Fail("bounds");
            var point = new Point(x,y);
            int pos = (y << 16) | x;
            if (op == "scroll")
            {
                int steps = request.GetProperty("steps").GetInt32();
                if (steps is < -5 or 0 or > 5 || !ClientToScreen(window, ref point)) return Fail("scroll");
                sent = PostMessage(window, 0x200, 0, pos) &&
                    PostMessage(window, 0x20A, (steps * 120) << 16, (point.Y << 16) | (point.X & 65535));
            }
            else
                sent = PostMessage(window, 0x200, 0, pos) &&
                    PostMessage(window, 0x201, 1, pos) && PostMessage(window, 0x202, 0, pos);
        }
        return sent ? "{\"ok\":true,\"queued\":true}" : Fail("input");
    }

    [DllImport("kernel32.dll")] private static extern bool GetNamedPipeClientSessionId(Microsoft.Win32.SafeHandles.SafePipeHandle pipe, out uint session);
    [DllImport("user32.dll")] private static extern bool GetClientRect(nint hwnd, out Rectangle rect);
    [DllImport("user32.dll")] private static extern bool ClientToScreen(nint hwnd, ref Point point);
    [DllImport("user32.dll")] private static extern bool IsWindowVisible(nint hwnd);
    [DllImport("user32.dll")] private static extern bool IsIconic(nint hwnd);
    [DllImport("user32.dll")] private static extern uint GetWindowThreadProcessId(nint hwnd, out uint id);
    [DllImport("user32.dll")] private static extern nint GetForegroundWindow();
    [DllImport("user32.dll")] private static extern uint MapVirtualKey(uint key, uint type);
    [DllImport("user32.dll")] private static extern bool PrintWindow(nint hwnd, nint dc, uint flags);
    [DllImport("user32.dll")] private static extern bool PostMessage(nint hwnd, uint msg, nint w, nint l);
}
