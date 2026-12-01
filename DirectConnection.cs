using System.Diagnostics;
using System.Text.Json;
using System.Xml.Linq;
using static LinkDesk.UiText;

namespace LinkDesk;

internal sealed class DirectConnection(Process process) : IDisposable
{
    public const string Address = "127.0.0.1:57989";
    public const int MaxCodeLength = 12000;

    public static DirectConnection Open(bool host, bool ipv6)
    {
        var executable = Path.Combine(AppContext.BaseDirectory, "direct", "LinkDeskDirect.exe");
        if (!File.Exists(executable))
            throw new InvalidOperationException(T("当前安装缺少 UDP 直连组件。"));
        var start = new ProcessStartInfo(executable)
        {
            UseShellExecute = false, CreateNoWindow = true, RedirectStandardInput = true,
            RedirectStandardOutput = true, RedirectStandardError = true
        };
        start.ArgumentList.Add(host ? (ipv6 ? "host6" : "host") : "client");
        var child = Process.Start(start) ?? throw new InvalidOperationException(T("无法启动 UDP 直连组件。"));
        child.ErrorDataReceived += (_, _) => { };
        child.BeginErrorReadLine();
        return new(child);
    }

    public Task SendAsync(string code) => process.StandardInput.WriteLineAsync(code);

    public async Task<string> WaitForAsync(string expected, CancellationToken token)
    {
        var line = await process.StandardOutput.ReadLineAsync(token);
        var notification = line is null ? null : JsonSerializer.Deserialize<Notification>(line);
        if (notification?.State == expected)
            return notification.Value;
        throw new InvalidOperationException(notification?.State == "error" ? Explain(notification.Value) : T("UDP 直连已断开。"));
    }

    private static string Explain(string value) => value.Split(':')[0] switch
    {
        "invalidCode" => T("连接码格式无效，请重新复制完整内容。"),
        "wrongOffer" => T("确认码与这次生成的邀请不匹配。"),
        "expired" => T("邀请已过期，请重新生成。"),
        "iceDiscovery" when value.Contains("no udp6 candidates", StringComparison.Ordinal) =>
            T("当前网络未取得可用于直连的公网 IPv6 地址。"),
        "iceDiscovery" => T("无法获取可用的 UDP 直连地址。请检查网络。"),
        "iceFailed" => T("UDP 直连失败。请检查两端网络是否允许直连。"),
        "authenticationFailed" => T("直连加密验证失败。请重新交换连接码。"),
        "portsBusy" => T("本机直连端口被占用。请关闭其他直连会话后重试。"),
        "hostUnavailable" => T("被控服务不可用，请检查服务状态。"),
        _ => T("UDP 直连已断开。")
    };

    public static async Task<string> GetProfileAsync(CancellationToken token)
    {
        using var http = new HttpClient(new SocketsHttpHandler { UseProxy = false })
        {
            MaxResponseContentBufferSize = 65536, Timeout = TimeSpan.FromSeconds(7)
        };
        var response = await http.GetStringAsync($"http://{Address}/serverinfo?uniqueid=0&uuid={Guid.NewGuid()}", token);
        var info = XDocument.Parse(response).Root;
        if ((string?)info?.Attribute("status_code") != "200" ||
            !Guid.TryParse((string?)info?.Element("uniqueid"), out var device))
            throw new InvalidOperationException(T("被控服务不可用，请检查服务状态。"));
        var profile = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),
            "LinkDesk", "direct-devices", device.ToString("N"));
        Directory.CreateDirectory(profile);
        using (File.Open(Path.Combine(profile, "portable.dat"), FileMode.OpenOrCreate)) { }
        return profile;
    }

    public static void Launch(string profile, params string[] arguments)
    {
        var executable = Path.Combine(AppContext.BaseDirectory, "stream", "LinkDeskStream.exe");
        if (!File.Exists(executable)) throw new InvalidOperationException(T("当前安装缺少 LinkDesk 串流组件。"));
        var start = new ProcessStartInfo(executable) { WorkingDirectory = profile, UseShellExecute = false };
        start.Environment["LINKDESK_DIRECT"] = "1";
        foreach (var argument in arguments)
            start.ArgumentList.Add(argument);
        using var streamer = Process.Start(start) ?? throw new InvalidOperationException(T("无法启动 LinkDesk 串流组件。"));
    }

    public void Dispose()
    {
        try { process.StandardInput.Close(); }
        catch (IOException) { }
        finally { process.Dispose(); }
    }

    private sealed record Notification(string State, string Value);
}
