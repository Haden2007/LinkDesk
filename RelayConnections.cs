using System.Diagnostics;
using System.Security.Cryptography;
using System.Text.Json;
using System.Xml.Linq;
using static LinkDesk.UiText;

namespace LinkDesk;

internal sealed class RelayConnections : IDisposable
{
    public const string VisitorAddress = "[::1]";
    public static readonly string ConfigurationPath = Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "LinkDesk", "relay.json");
    private static readonly int[] TcpPorts = [47984, 47989, 48010];
    private static readonly int[] UdpPorts = [47998, 47999, 48000, 48002];
    private RelayProcess? host;
    private RelayProcess? visitor;
    private string? code;

    public string? ActiveCode => host is { Running: true } ? code : null;

    public async Task<string> ShareAsync()
    {
        if (ActiveCode is { } active) return active;
        StopSharing();
        var secret = Convert.ToHexStringLower(RandomNumberGenerator.GetBytes(24));
        host = await StartAsync(secret, receive: true);
        return code = "LD-" + secret;
    }

    public void StopSharing()
    {
        // Keep the handle if Windows refused to stop an active relay. The
        // user can still see the sharing state and explicitly retry.
        if (host is not null && !host.TryStop())
            throw new InvalidOperationException(T("无法停止中继，请重试。"));
        host = null;
        code = null;
    }

    public async Task<string> OpenAsync(string ticket)
    {
        var normalized = ticket.Trim().ToLowerInvariant();
        if (normalized.Length != 51 || !normalized.StartsWith("ld-", StringComparison.Ordinal)
            || normalized[3..].Any(character => !Uri.IsHexDigit(character)))
            throw new ArgumentException(T("请输入有效的 LinkDesk 连接码。"));
        if (string.Equals(ActiveCode, ticket.Trim(), StringComparison.OrdinalIgnoreCase))
            throw new ArgumentException(T("请在另一台设备输入此连接码。"));

        if (visitor is not null && !visitor.TryStop())
            throw new InvalidOperationException(T("无法停止中继，请重试。"));
        visitor = null;
        var connection = await StartAsync(normalized[3..], receive: false);
        try
        {
            using var http = new HttpClient(new SocketsHttpHandler { UseProxy = false })
            {
                MaxResponseContentBufferSize = 65536,
                Timeout = TimeSpan.FromSeconds(5)
            };
            var response = await http.GetStringAsync($"http://{VisitorAddress}:47989/serverinfo?uniqueid=0&uuid={Guid.NewGuid()}");
            var info = XDocument.Parse(response).Root;
            if ((string?)info?.Attribute("status_code") != "200" ||
                !Guid.TryParse((string?)info?.Element("uniqueid"), out var device))
                throw new InvalidOperationException(T("中继未收到被控端的有效响应。"));
            var profile = Path.Combine(Path.GetDirectoryName(ConfigurationPath)!, "relay-devices", device.ToString("N"));
            Directory.CreateDirectory(profile);
            using (File.Open(Path.Combine(profile, "portable.dat"), FileMode.OpenOrCreate)) { }
            visitor = connection;
            return profile;
        }
        catch
        {
            connection.Dispose();
            throw;
        }
    }

    public static void LaunchStreamer(string profile, params string[] args)
    {
        var path = Path.Combine(AppContext.BaseDirectory, "stream", "LinkDeskStream.exe");
        if (!File.Exists(path)) throw new InvalidOperationException(T("当前安装缺少 LinkDesk 串流组件。"));
        var start = new ProcessStartInfo(path) { WorkingDirectory = profile, UseShellExecute = false };
        foreach (var argument in args) start.ArgumentList.Add(argument);
        DesktopStreams.Start(start);
    }

    public void Dispose()
    {
        host?.Dispose();
        host = null;
        code = null;
        visitor?.Dispose();
        visitor = null;
    }

    public static void ImportConfiguration(string source)
    {
        var document = File.ReadAllText(source);
        ParseSettings(document);
        var directory = Path.GetDirectoryName(ConfigurationPath)!;
        Directory.CreateDirectory(directory);
        var pending = Path.Combine(directory, Guid.NewGuid() + ".json");
        try
        {
            File.WriteAllText(pending, document);
            File.Move(pending, ConfigurationPath, overwrite: true);
        }
        finally { File.Delete(pending); }
    }

    internal static int LocalPortOffset(bool receive, Func<int> readHostBase)
    {
        if (!receive) return 0;
        try { return readHostBase() - HostRoute.StandardBase; }
        catch (Exception error) when (error is InvalidDataException or IOException or
            UnauthorizedAccessException or System.Security.SecurityException)
        {
            // Only HostRoute may decide a missing marker means the standard
            // ports. A damaged or locked marker must stop relay setup.
            throw new InvalidOperationException(T("服务已启动，串流端口尚未就绪。稍后再检查，若仍失败请修复安装。"), error);
        }
    }

    private static async Task<RelayProcess> StartAsync(string secret, bool receive)
    {
        if (!File.Exists(ConfigurationPath))
            throw new InvalidOperationException(F("请先配置自建中继。配置文件路径为 {0}", ConfigurationPath));
        var config = ParseSettings(await File.ReadAllTextAsync(ConfigurationPath));
        var executable = Path.Combine(AppContext.BaseDirectory, "relay", "LinkDeskRelay.exe");
        if (!File.Exists(executable))
            throw new InvalidOperationException(T("当前安装缺少 LinkDesk 中继组件。"));

        var device = Convert.ToHexStringLower(SHA256.HashData(Convert.FromHexString(secret)))[..24];
        var offset = LocalPortOffset(receive, HostRoute.ReadBase);
        var ports = TcpPorts.Select(port => (port, "stcp")).Concat(UdpPorts.Select(port => (port, "sudp"))).ToArray();
        var definitions = ports.Select(entry =>
        {
            var (port, type) = entry;
            var name = $"linkdesk-{device}-{port}";
            return receive
                ? (object)new { name, type, secretKey = secret, localIP = "127.0.0.1", localPort = port + offset }
                : new { name, type, secretKey = secret, serverName = name, bindAddr = "::1", bindPort = port };
        });
        var document = new Dictionary<string, object>
        {
            ["serverAddr"] = config.Server!,
            ["serverPort"] = config.Port,
            ["auth"] = new { method = "token", token = config.Token },
            ["transport"] = new
            {
                tls = new { enable = true, trustedCaFile = config.TrustedCaFile, serverName = config.Server }
            },
            ["log"] = new { to = "console", disablePrintColor = true },
            [receive ? "proxies" : "visitors"] = definitions
        };
        var file = Path.Combine(Path.GetDirectoryName(ConfigurationPath)!, $"relay-{Guid.NewGuid():N}.json");
        await File.WriteAllTextAsync(file, JsonSerializer.Serialize(document));
        var start = new ProcessStartInfo(executable)
        {
            UseShellExecute = false,
            CreateNoWindow = true,
            RedirectStandardOutput = true,
            RedirectStandardError = true
        };
        start.ArgumentList.Add("-c");
        start.ArgumentList.Add(file);
        Process? process = null;
        try
        {
            process = new Process { StartInfo = start, EnableRaisingEvents = true };
            var connected = new TaskCompletionSource(TaskCreationOptions.RunContinuationsAsynchronously);
            var count = 0;
            var readyText = receive ? "start proxy success" : "start visitor success";
            process.OutputDataReceived += (_, args) =>
            {
                if (args.Data?.Contains(readyText, StringComparison.Ordinal) == true &&
                    Interlocked.Increment(ref count) == ports.Length)
                    connected.TrySetResult();
            };
            process.ErrorDataReceived += (_, _) => { };
            process.Exited += (_, _) => connected.TrySetException(
                new InvalidOperationException(T("中继连接失败。请检查服务地址、证书和授权令牌。")));
            if (!process.Start())
                throw new InvalidOperationException(T("无法启动 LinkDesk 中继组件。"));
            process.BeginOutputReadLine();
            process.BeginErrorReadLine();
            await connected.Task.WaitAsync(TimeSpan.FromSeconds(12));
            return new RelayProcess(process, file);
        }
        catch
        {
            if (process is not null) new RelayProcess(process, file).Dispose();
            else File.Delete(file);
            throw;
        }
    }

    private static Settings ParseSettings(string json)
    {
        var config = JsonSerializer.Deserialize<Settings>(json,
            new JsonSerializerOptions { PropertyNameCaseInsensitive = true });
        if (config is null || !RemoteConnections.IsHostAddress(config.Server ?? "") ||
            config.Port is < 1 or > 65535 || string.IsNullOrWhiteSpace(config.Token) ||
            !Path.IsPathFullyQualified(config.TrustedCaFile ?? "") || !File.Exists(config.TrustedCaFile))
            throw new InvalidOperationException(T("中继配置无效。请检查服务器、端口、授权令牌和 CA 证书路径。"));
        return config;
    }

    private sealed record Settings(string? Server, int Port, string? Token, string? TrustedCaFile);

    internal sealed class RelayProcess(Process process, string file) : IDisposable
    {
        private bool released;
        public bool Running
        {
            get
            {
                if (released) return false;
                try { return !process.HasExited; }
                catch (InvalidOperationException) { return false; }
                catch (System.ComponentModel.Win32Exception) { return true; }
            }
        }

        public bool TryStop()
        {
            if (released) return true;
            try
            {
                if (Running)
                {
                    process.Kill(entireProcessTree: true);
                    if (!process.WaitForExit(2000)) return false;
                }
            }
            catch (Exception error) when (error is InvalidOperationException or
                System.ComponentModel.Win32Exception or AggregateException)
            {
                if (Running) return false;
            }
            Release();
            return true;
        }

        private void Release()
        {
            released = true;
            process.Dispose();
            try { File.Delete(file); }
            catch (IOException) { }
            catch (UnauthorizedAccessException) { }
        }

        public void Dispose()
        {
            if (!TryStop()) Release();
        }
    }
}
