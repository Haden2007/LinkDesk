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

    internal static bool HasRunningClient()
    {
        try { return clients.Any(client => !client.HasExited); }
        catch (Exception ex) when (ex is InvalidOperationException or System.ComponentModel.Win32Exception)
        {
            // A failed status check must not approve an unattended exit.
            return true;
        }
    }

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

    internal static bool PrepareLaunch(ProcessStartInfo start, string expectedClient)
    {
        var options = start.ArgumentList.TakeWhile(arg => arg != "--").ToArray();
        var stream = options.FirstOrDefault() == "stream";
        var bundled = string.Equals(Path.GetFullPath(start.FileName), expectedClient, StringComparison.OrdinalIgnoreCase);
        if (!options.Contains("--view-only"))
        {
            if (start.Environment.ContainsKey("LINKDESK_REQUIRE_VIEW_ONLY"))
                throw new InvalidOperationException(T("仅观看参数缺失，已取消连接。"));
            return bundled && stream && options.Contains("--absolute-mouse");
        }

        // A mixed-version install must never start a controller as fallback.
        // This marker is a compatibility check, not a substitute for code signing.
        if (!bundled || !stream || start.UseShellExecute ||
            start.ArgumentList.Count != options.Length + 3 ||
            !string.Equals(start.ArgumentList[^1], "Desktop", StringComparison.OrdinalIgnoreCase) ||
            File.ReadAllBytes(start.FileName).AsSpan().IndexOf("LinkDeskViewOnlyV1: input disabled"u8) < 0)
            throw new InvalidOperationException(T("串流组件不支持仅观看，请安装完整的新版 LinkDesk。"));
        start.Environment["LINKDESK_REQUIRE_VIEW_ONLY"] = "1";
        start.Environment["LINKDESK_VIEW_LANGUAGE"] = UiText.Language;
        return false;
    }

    internal static void ValidateRuntime(string folder)
    {
        string? issue = StreamingRuntime.FirstIssue(name => StreamingRuntime.Read(Path.Combine(folder, name)));
        if (issue != null)
            throw new InvalidOperationException(T("串流组件缺失或版本不匹配，请重新安装完整版 LinkDesk。") + "  " + issue.Replace("|", " / "));
    }

    public static void Start(ProcessStartInfo start)
    {
        bool allowAgent = PrepareLaunch(start, bundledClient);
        bool bundled = string.Equals(Path.GetFullPath(start.FileName), bundledClient, StringComparison.OrdinalIgnoreCase);
        if (bundled) ValidateRuntime(Path.GetDirectoryName(bundledClient)!);
        var process = Process.Start(start) ?? throw new InvalidOperationException(T("无法启动 LinkDesk 串流组件。"));
        if (!bundled)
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
        agentTarget = allowAgent ? process : null;
    }

    public static async Task StopAsync()
    {
        agentTarget = null;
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
