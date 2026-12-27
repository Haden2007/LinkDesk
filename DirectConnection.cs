using System.Diagnostics;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using System.Xml.Linq;
using static LinkDesk.UiText;

namespace LinkDesk;

internal sealed class DirectConnection(Process process, bool iroh = false) : IDisposable
{
    // Keep permanent coordinator, profile and protocol failures distinct
    // even when their translated messages happen to match a network error.
    internal sealed class Interrupted(string message) : InvalidOperationException(message);
    internal sealed class Rejected(bool busy) : InvalidOperationException(busy
        ? T("邀请服务繁忙，请稍后重试。") : T("邀请请求被拒，请检查连接码和信令设置。"));

    public const string Address = "127.0.0.1:57989";
    private string? mediaBase;
    public bool IsIroh { get; } = iroh;
    public static bool IsIrohCode(string code) => code.StartsWith("LD-I1-", StringComparison.Ordinal);
    public const int MaxCodeLength = 12000;
    public const int MaxClipboardBytes = 16 * 1024;
    private static readonly UTF8Encoding ClipboardEncoding = new(false, true);

    public static bool TryReadClipboard(ReadOnlySpan<char> payload, out string text)
    {
        text = "";
        if (payload.IsEmpty || payload.Length > ((MaxClipboardBytes + 2) / 3) * 4 ||
            payload.Length % 4 != 0 || payload.ContainsAny(" \t\r\n")) return false;
        var bytes = new byte[Math.Min(MaxClipboardBytes, payload.Length / 4 * 3)];
        if (!Convert.TryFromBase64Chars(payload, bytes, out int length) || length == 0 ||
            bytes.AsSpan(0, length).Contains((byte)0)) return false;
        try { text = ClipboardEncoding.GetString(bytes, 0, length); }
        catch (DecoderFallbackException) { return false; }
        return true;
    }
    public static string LocalInvitationProfile => Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "LinkDesk", "direct-invitation.dat");
    private static string LocalInvitationPreference => Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "LinkDesk", "direct-invitation-enabled.dat");
    internal static InvitationStore Invitations { get; } = new(LocalInvitationProfile, LocalInvitationPreference);

    public static bool IsFixedCode(string code) => code.StartsWith("LD-R-", StringComparison.Ordinal) ||
        code.StartsWith("LD-F-", StringComparison.Ordinal);
    public static bool IsSignaledCode(string code) => code.StartsWith("LD-D-", StringComparison.Ordinal) || IsFixedCode(code) || IsIrohCode(code);

    private static readonly string SignalFile = Path.Combine(Path.GetDirectoryName(LocalInvitationProfile)!, "signal-origin.txt");
    private readonly SemaphoreSlim commandWriter = new(1, 1);
    private int closing;
    // Audio frames bypass the window message loop and are never logged or
    // surfaced as status text. The subscriber may only queue PCM here.
    public Action<string>? OnVoiceFrame { get; set; }

    public const string DefaultSignalOrigin = "https://linkdesk-fixed-haden2007.pages.dev";

    private static string DirectOnlyFile => Path.Combine(Path.GetDirectoryName(LocalInvitationProfile)!, "direct-only.flag");
    public static bool DirectOnlyManaged => Environment.GetEnvironmentVariable("LINKDESK_DIRECT_ONLY") == "1";
    public static bool AllowFallback => !DirectOnlyManaged && !File.Exists(DirectOnlyFile);

    public static void SetFallback(bool enabled)
    {
        Directory.CreateDirectory(Path.GetDirectoryName(DirectOnlyFile)!);
        if (enabled) File.Delete(DirectOnlyFile);
        else File.WriteAllText(DirectOnlyFile, "1");
    }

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
        string? uploadDestination = null, bool keepInvitation = false, bool checkOnly = false, bool useIroh = false, bool talkOnly = false)
    {
        if (talkOnly && (host || useIroh || keepInvitation || checkOnly || sharedFile != null || uploadDestination != null))
            throw new InvalidOperationException(T("仅语音需要两台新版电脑和普通固定连接码。"));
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
        var role = host ? (useIroh ? "host" : "host6-local") : talkOnly ? "talk-client" : "client";
        if (!useIroh && !AllowFallback) start.Environment["LINKDESK_DIRECT_ONLY"] = "1";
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
        ObjectDisposedException.ThrowIf(Volatile.Read(ref closing) != 0, this);
        await commandWriter.WaitAsync().ConfigureAwait(false);
        try
        {
            ObjectDisposedException.ThrowIf(Volatile.Read(ref closing) != 0, this);
            await process.StandardInput.WriteLineAsync(code).ConfigureAwait(false);
        }
        finally { commandWriter.Release(); }
    }

    public Task SendClipboardAsync(string generation, byte[] text) =>
        SendAsync("clipboard " + generation + ":" + Convert.ToBase64String(text));

    public Task AllowClipboardReceiveAsync(string generation, bool allow) =>
        SendAsync("clipboard-receive " + generation + (allow ? ":allow" : ":deny"));

    public async Task<string> WaitForAsync(string expected, CancellationToken token, Action? fallback = null)
    {
        var (state, value) = await ReadAsync(token);
        if (expected == "connected" && state == "fallback" && value == "iroh")
        {
            fallback?.Invoke();
            (state, value) = await ReadAsync(token);
        }
        if (state == expected) return value;
        throw new InvalidOperationException(T("UDP 直连已断开。"));
    }

    public async Task<(string State, string Value)> ReadAsync(CancellationToken token)
    {
        while (true)
        {
            Notification? notification;
            try
            {
                var line = await process.StandardOutput.ReadLineAsync(token).ConfigureAwait(false);
                token.ThrowIfCancellationRequested();
                if (line is null) throw Closed(interrupted: true);
                notification = JsonSerializer.Deserialize<Notification>(line);
            }
            catch (Exception e) when (e is JsonException or IOException or ObjectDisposedException ||
                (Volatile.Read(ref closing) != 0 && e is InvalidOperationException or ArgumentException))
            {
                token.ThrowIfCancellationRequested();
                throw Closed(interrupted: e is IOException);
            }
            token.ThrowIfCancellationRequested();
            if (Volatile.Read(ref closing) != 0 || string.IsNullOrWhiteSpace(notification?.State))
                throw Closed();
            var state = notification.State;
            var value = notification.Value ?? "";
            if (state == "voiceFrame")
            {
                if (value.Length != 0) OnVoiceFrame?.Invoke(value);
                continue;
            }
            if (state == "error")
            {
                var reason = value.Split(':', 2)[0];
                if (!IsIroh && reason == "signalingRejected")
                    throw new Rejected(value is "signalingRejected: HTTP 429" or "signalingRejected: HTTP 503");
                var notice = Explain(value);
                if (!IsIroh && reason is "signalingUnavailable" or "signalingSavedAddress" or
                    "iceDiscovery" or "iceFailed")
                    throw new Interrupted(notice);
                throw new InvalidOperationException(notice);
            }
            if (state == "connected")
            {
                var suffix = value.Split(' ')[^1];
                mediaBase = suffix is "media=37998" or "media=35998" or "media=33998" ? suffix[6..] : null;
            }
            return (state, value);
        }
    }

    private InvalidOperationException Closed(bool interrupted = false)
    {
        var message = T(IsIroh ? "iroh 实验连接已结束。" : "UDP 直连已断开。");
        return interrupted && !IsIroh && Volatile.Read(ref closing) == 0
            ? new Interrupted(message) : new InvalidOperationException(message);
    }

    internal static string? RouteNotice(string path) => path.Split(' ')[0] switch
    {
        "iroh-relay" => T("已通过 iroh 加密中继建立连接。"),
        "iroh-direct" => T("已通过 iroh 备用直连建立连接。"),
        _ => null
    };

    private static string Explain(string value) => value.Split(':')[0] switch
    {
        "invalidCode" => T("连接码格式无效，请重新复制完整内容。"),
        "irohBind" or "noRoute" => T("iroh 未找到可用网络，请检查网络或使用原邀请方式。"),
        "irohDirect" => T("iroh 直连失败。请检查实验码是否仍有效，或使用原邀请方式。"),
        "talkUnavailable" => T("仅语音需要两台新版电脑和普通固定连接码。"),
        "fallbackUnavailable" => T("直连未成功，iroh 备用连接也不可用。请稍后重试。"),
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
        var profile = ProfilePath(device);
        Directory.CreateDirectory(profile);
        using (File.Open(Path.Combine(profile, "portable.dat"), FileMode.OpenOrCreate)) { }
        var name = ((string?)info?.Element("hostname"))?.Trim();
        return (profile, device, string.IsNullOrWhiteSpace(name) ? device.ToString("D") : name);
    }

    internal static string ProfilePath(Guid device) => Path.Combine(Environment.GetFolderPath(
        Environment.SpecialFolder.LocalApplicationData), "LinkDesk", "direct-devices", device.ToString("N"));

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
        if (Interlocked.Exchange(ref closing, 1) != 0) return;
        OnVoiceFrame = null;
        _ = CloseAfterWritesAsync();
    }

    // StreamWriter.Close cannot race WriteLineAsync. In particular a final
    // microphone packet can be in flight when a user closes the window.
    // Never wait on the UI thread for a helper whose input pipe is full.
    private async Task CloseAfterWritesAsync()
    {
        bool acquired = false;
        try
        {
            acquired = await commandWriter.WaitAsync(TimeSpan.FromSeconds(2)).ConfigureAwait(false);
            if (!acquired)
            {
                if (!process.HasExited) process.Kill();
                await commandWriter.WaitAsync().ConfigureAwait(false);
                acquired = true;
            }
            process.StandardInput.Close();
        }
        catch (Exception e) when (e is IOException or InvalidOperationException or System.ComponentModel.Win32Exception) { }
        finally
        {
            process.Dispose();
            if (acquired) commandWriter.Release();
        }
    }

    private sealed record Notification(string? State, string? Value);
}
