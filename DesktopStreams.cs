using System.Diagnostics;
using System.Runtime.InteropServices;
using System.Text;
using static LinkDesk.UiText;

namespace LinkDesk;

internal static class DesktopStreams
{
    private static readonly List<Process> clients = [];
    private static readonly string bundledClient = Path.Combine(AppContext.BaseDirectory, "stream", "LinkDeskStream.exe");
    private static Process? agentTarget;

    public static Process? SingleDesktop()
    {
        if (agentTarget is not { HasExited: false } || clients.Count(p => !p.HasExited) != 1) return null;
        agentTarget.Refresh();
        var handle = agentTarget.MainWindowHandle;
        var cls = new StringBuilder(64);
        return handle != 0 && GetClassName(handle, cls, cls.Capacity) > 0 &&
            cls.ToString() == "SDL_app" ? agentTarget : null;
    }

    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    private static extern int GetClassName(nint hwnd, StringBuilder name, int size);

    public static void Start(ProcessStartInfo start)
    {
        var process = Process.Start(start) ?? throw new InvalidOperationException(T("无法启动 LinkDesk 串流组件。"));
        if (!string.Equals(Path.GetFullPath(start.FileName), bundledClient, StringComparison.OrdinalIgnoreCase))
        {
            process.Dispose();
            return;
        }
        foreach (var previous in clients.Where(client => client.HasExited).ToArray())
        {
            clients.Remove(previous);
            previous.Dispose();
        }
        clients.Add(process);
        agentTarget = start.ArgumentList.FirstOrDefault() == "stream" &&
            start.ArgumentList.Contains("--absolute-mouse") ? process : null;
    }

    public static async Task StopAsync()
    {
        foreach (var client in clients.ToArray())
        {
            if (!client.HasExited)
            {
                client.CloseMainWindow();
                using var timeout = new CancellationTokenSource(TimeSpan.FromSeconds(3));
                try { await client.WaitForExitAsync(timeout.Token); }
                catch (OperationCanceledException) { if (!client.HasExited) client.Kill(); }
                await client.WaitForExitAsync();
            }
            clients.Remove(client);
            client.Dispose();
        }
    }
}
