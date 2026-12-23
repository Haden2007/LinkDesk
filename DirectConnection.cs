using System.Diagnostics;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using System.Xml.Linq;
using static LinkDesk.UiText;

namespace LinkDesk;

internal sealed class DirectConnection(Process process, bool iroh = false) : IDisposable
{
    public const string Address = "127.0.0.1:57989";
    private string? mediaBase;
    public bool IsIroh { get; } = iroh;
    public static bool IsIrohCode(string code) => code.StartsWith("LD-I1-", StringComparison.Ordinal);
    public const int MaxCodeLength = 12000;
    public const int MaxClipboardBytes = 16 * 1024;
    public static string LocalInvitationProfile => Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "LinkDesk", "direct-invitation.dat");
    public static string LocalInvitationPreference => Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "LinkDesk", "direct-invitation-enabled.dat");
    public static bool HasSavedInvitation => File.Exists(LocalInvitationProfile) && KeepLocalInvitationByDefault;

    public static bool KeepLocalInvitationByDefault
    {
        get
        {
            try
            {
                return !File.Exists(LocalInvitationPreference) ||
                    File.ReadAllText(LocalInvitationPreference).Trim() == "1";
            }
            catch (IOException) { return true; }
            catch (UnauthorizedAccessException) { return true; }
        }
    }

    public static void SaveLocalInvitationPreference(bool enabled)
    {
        Directory.CreateDirectory(Path.GetDirectoryName(LocalInvitationPreference)!);
        File.WriteAllText(LocalInvitationPreference, enabled ? "1" : "0");
    }

    public static bool IsFixedCode(string code) => code.StartsWith("LD-R-", StringComparison.Ordinal) ||
        code.StartsWith("LD-F-", StringComparison.Ordinal);
    public static bool IsSignaledCode(string code) => code.StartsWith("LD-D-", StringComparison.Ordinal) || IsFixedCode(code) || IsIrohCode(code);

    private static readonly string SignalFile = Path.Combine(Path.GetDirectoryName(LocalInvitationProfile)!, "signal-origin.txt");
    private readonly SemaphoreSlim commandWriter = new(1, 1);

    public const string DefaultSignalOrigin = "https://linkdesk-fixed-haden2007.pages.dev";

    public static string ReadSignalOrigin()
    {
        var configured = File.Exists(SignalFile) ? File.ReadAllText(SignalFile).Trim() : "";
        if (configured.Length > 0) return configured;
        var managed = Environment.GetEnvironmentVariable("LINKDESK_SIGNAL_URL")?.Trim();
        return string.IsNullOrEmpty(managed) ? DefaultSignalOrigin : managed;
    }

    public static void SaveSignalOrigin(string value)
    {
        value = value.Trim();
        if (value.Length > 0)
        {
            if (!Uri.TryCreate(value, UriKind.Absolute, out var uri) || uri.Scheme != Uri.UriSchemeHttps ||
                uri.UserInfo.Length != 0 || uri.AbsolutePath != "/" || uri.Query.Length != 0 || uri.Fragment.Length != 0 ||
                uri.HostNameType == UriHostNameType.Unknown || uri.Port < 1)
                throw new InvalidOperationException(T("请输入不含路径的 HTTPS 信令地址。"));
            value = uri.GetLeftPart(UriPartial.Authority);
        }
        Directory.CreateDirectory(Path.GetDirectoryName(SignalFile)!);
        var next = SignalFile + "." + Guid.NewGuid().ToString("N") + ".tmp";
        try { File.WriteAllText(next, value); File.Move(next, SignalFile, true); }
        finally { File.Delete(next); }
    }

    public static string ProtectInvitation(string code) => Convert.ToBase64String(
        ProtectedData.Protect(Encoding.UTF8.GetBytes(code), null, DataProtectionScope.CurrentUser));

    public static string ReadInvitation(RemoteDevice device)
    {
        try
        {
            return Encoding.UTF8.GetString(ProtectedData.Unprotect(Convert.FromBase64String(device.Invitation!),
                null, DataProtectionScope.CurrentUser));
        }
        catch (Exception e) when (e is CryptographicException or FormatException or ArgumentNullException)
        {
            throw new InvalidOperationException(T("无法读取已保存的邀请，请重新导入固定设备邀请。"), e);
        }
    }

    public static async Task<string> CheckInvitationAsync(RemoteDevice device, CancellationToken token)
    {
        using var helper = Open(false, checkOnly: true);
        await helper.SendAsync(ReadInvitation(device));
        return await helper.WaitForAsync("available", token);
    }

    public static DirectConnection Open(bool host, string? sharedFile = null,
        string? uploadDestination = null, bool keepInvitation = false, bool checkOnly = false, bool useIroh = false)
    {
        if (useIroh && (keepInvitation || checkOnly || sharedFile is not null || uploadDestination is not null))
            throw new InvalidOperationException(T("iroh 实验仅支持临时桌面连接。"));
        var executable = Path.Combine(AppContext.BaseDirectory, "direct", useIroh ? "LinkDeskIroh.exe" : "LinkDeskDirect.exe");
        if (!File.Exists(executable))
            throw new InvalidOperationException(T("当前安装缺少 UDP 直连组件。"));
        var start = new ProcessStartInfo(executable)
        {
            UseShellExecute = false, CreateNoWindow = true, RedirectStandardInput = true,
            RedirectStandardOutput = true, RedirectStandardError = true,
            StandardInputEncoding = new UTF8Encoding(false)
        };
        // Fixed invitations negotiate either address family through the shared signal service.
        var role = host ? (useIroh ? "host" : "host6-local") : "client";
        if (host && !useIroh) start.Environment["LINKDESK_SIGNAL_URL"] = ReadSignalOrigin();
        start.ArgumentList.Add(checkOnly ? "check-invitation" : role);
        if (host && keepInvitation)
        {
            start.ArgumentList.Add("--local-profile");
            start.ArgumentList.Add(LocalInvitationProfile);
        }
        if (host && sharedFile is not null)
        {
            start.ArgumentList.Add("--share-file");
            start.ArgumentList.Add(sharedFile);
        }
        if (host && uploadDestination is not null)
        {
            start.ArgumentList.Add("--receive-file");
            start.ArgumentList.Add(uploadDestination);
        }
        var child = Process.Start(start) ?? throw new InvalidOperationException(T("无法启动 UDP 直连组件。"));
        child.ErrorDataReceived += (_, _) => { };
        child.BeginErrorReadLine();
        return new(child, useIroh);
    }

    public async Task SendAsync(string code)
    {
        await commandWriter.WaitAsync().ConfigureAwait(false);
        try { await process.StandardInput.WriteLineAsync(code).ConfigureAwait(false); }
        finally { commandWriter.Release(); }
    }

    public Task SendClipboardAsync(string generation, byte[] text) =>
        SendAsync("clipboard " + generation + ":" + Convert.ToBase64String(text));

    public Task AllowClipboardReceiveAsync(string generation, bool allow) =>
        SendAsync("clipboard-receive " + generation + (allow ? ":allow" : ":deny"));

    public async Task<string> WaitForAsync(string expected, CancellationToken token)
    {
        var (state, value) = await ReadAsync(token);
        if (state == expected) return value;
        throw new InvalidOperationException(T("UDP 直连已断开。"));
    }

    public async Task<(string State, string Value)> ReadAsync(CancellationToken token)
    {
        var line = await process.StandardOutput.ReadLineAsync(token);
        var notification = line is null ? null : JsonSerializer.Deserialize<Notification>(line);
        if (notification is null || notification.State == "error")
            throw new InvalidOperationException(notification is null
                ? T(IsIroh ? "iroh 实验连接已结束。" : "UDP 直连已断开。") : Explain(notification.Value));
        if (notification.State == "connected")
        {
            var suffix = notification.Value.Split(' ')[^1];
            mediaBase = suffix is "media=37998" or "media=35998" or "media=33998" ? suffix[6..] : null;
        }
        return (notification.State, notification.Value);
    }

    private static string Explain(string value) => value.Split(':')[0] switch
    {
        "invalidCode" => T("连接码格式无效，请重新复制完整内容。"),
        "irohBind" or "noRoute" => T("iroh 未找到可用网络，请检查网络或使用原邀请方式。"),
        "irohDirect" => T("iroh 直连失败。请检查实验码是否仍有效，或使用原邀请方式。"),
        "irohClosed" => T("iroh 实验连接已结束。"),
        "wrongOffer" => T("确认码与这次生成的邀请不匹配。"),
        "expired" => T("邀请已过期，请重新生成。"),
        "signalingUnavailable" or "signalingRejected" => T("连接协调服务不可用，请检查网络后重试。"),
        "signalingListen" => T("无法开启固定设备邀请，请检查网络地址和 TCP 48108。"),
        "signalingSavedAddress" => T("正在等待已保存的地址和邀请端口恢复。"),
        "signalingProfile" => T("无法读取或保存长期直连邀请。"),
        "signalingAuthentication" => T("连接参数校验失败，请重新生成邀请码。"),
        "signalingCA" => T("无法读取共享信令的 CA 证书。"),
        "iceDiscovery" or "no udp6 candidates" when value.Contains("no udp6 candidates", StringComparison.Ordinal) =>
            T("当前网络未取得可用于直连的公网 IPv6 地址。"),
        "iceDiscovery" => T("无法获取可用的 UDP 直连地址。请检查网络。"),
        "iceFailed" => T("UDP 直连失败。请检查两端网络是否允许直连。"),
        "authenticationFailed" => T("直连加密验证失败。请重新交换连接码。"),
        "portsBusy" => T("本机直连端口被占用。请关闭其他直连会话后重试。"),
        "hostUnavailable" => T("被控服务不可用，请检查服务状态。"),
        "fileUnavailable" => T("所选文件不可读取，或超过 32 GB。"),
        _ => T("UDP 直连已断开。")
    };

    public static async Task<(string Directory, Guid Id, string Name)> GetProfileAsync(CancellationToken token)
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
        var name = ((string?)info?.Element("hostname"))?.Trim();
        return (profile, device, string.IsNullOrWhiteSpace(name) ? device.ToString("D") : name);
    }

    public void Launch(string profile, bool singleCode, params string[] arguments)
    {
        var executable = Path.Combine(AppContext.BaseDirectory, "stream", "LinkDeskStream.exe");
        if (!File.Exists(executable)) throw new InvalidOperationException(T("当前安装缺少 LinkDesk 串流组件。"));
        var start = new ProcessStartInfo(executable) { WorkingDirectory = profile, UseShellExecute = false };
        start.Environment["LINKDESK_DIRECT"] = "1";
        start.Environment.Remove("LINKDESK_DIRECT_MEDIA_BASE");
        if (mediaBase is not null) start.Environment["LINKDESK_DIRECT_MEDIA_BASE"] = mediaBase;
        start.Environment["LINKDESK_SINGLE_CODE"] = singleCode ? "1" : "0";
        foreach (var argument in arguments)
            start.ArgumentList.Add(argument);
        DesktopStreams.Start(start);
    }

    public void Dispose()
    {
        try { process.StandardInput.Close(); }
        catch (IOException) { }
        finally { process.Dispose(); }
    }

    private sealed record Notification(string State, string Value);
}
