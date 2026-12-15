using System.Diagnostics;
using static LinkDesk.UiText;

namespace LinkDesk;

internal static class DesktopStreams
{
    private static readonly List<Process> clients = [];
    private static readonly string bundledClient = Path.Combine(AppContext.BaseDirectory, "stream", "LinkDeskStream.exe");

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
