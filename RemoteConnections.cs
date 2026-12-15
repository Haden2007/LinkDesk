using static LinkDesk.UiText;

using System.Diagnostics;
using System.Globalization;
using System.Net;
using System.Net.NetworkInformation;
using System.Net.Sockets;
using System.ServiceProcess;
using System.Text.Json;
using System.Text.RegularExpressions;
using Microsoft.Win32;

namespace LinkDesk;

internal sealed record RemoteDevice(string Name, string Address, string App, string Mac, string Broadcast)
{
    public Guid? DirectId { get; init; }
    public string? Invitation { get; init; }
    public override string ToString() => Name;
}

internal sealed record StreamPreset(string Id, string Name, string Resolution, string Fps, string Bitrate)
{
    public override string ToString() => Name;
}

internal sealed record ConnectionCheck(bool Reachable, long ElapsedMilliseconds);

internal sealed record LocalAddress(IPAddress Address, string Adapter, bool HasGateway, bool IsPhysical)
{
    public override string ToString() => $"{Address}   {Adapter}";
}

internal sealed record LocalSettings
{
    private static readonly string PathToSettings = Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "LinkDesk", "devices.json");

    public List<RemoteDevice> Devices { get; set; } = [];
    public string? MoonlightPath { get; set; }
    public string? StreamPresetId { get; init; }
    public bool PlayAudioOnHost { get; init; } = true;

    public static LocalSettings Load()
    {
        if (!File.Exists(PathToSettings)) return new LocalSettings();
        var settings = JsonSerializer.Deserialize<LocalSettings>(File.ReadAllText(PathToSettings));
        if (settings?.Devices is null || settings.Devices.Any(device => device is null ||
            string.IsNullOrEmpty(device.Name) || string.IsNullOrEmpty(device.Address) ||
            string.IsNullOrEmpty(device.App) || device.Mac is null || string.IsNullOrEmpty(device.Broadcast)))
            throw new JsonException(T("设备列表为空或格式无效。"));

        return settings;
    }

    public void Save()
    {
        var directory = Path.GetDirectoryName(PathToSettings)!;
        Directory.CreateDirectory(directory);
        var temporaryPath = Path.Combine(directory, Guid.NewGuid() + ".tmp");
        try
        {
            File.WriteAllText(temporaryPath, JsonSerializer.Serialize(this, new JsonSerializerOptions { WriteIndented = true }));
            File.Move(temporaryPath, PathToSettings, overwrite: true);
        }
        finally
        {
            File.Delete(temporaryPath);
        }
    }
}

internal static class RemoteConnections
{
    private const string SunshineServiceName = "SunshineService";
    private const string LinkDeskHostServiceName = "LinkDeskHostService";
    private const string ServicesRegistry = @"SYSTEM\CurrentControlSet\Services\";
    public const string SunshineDownload = "https://sunshine.lizardbyte.dev/";
    public const string SunshineWeb = "https://localhost:47990/";
    public const string MoonlightDownload = "https://moonlight-stream.org/#downloads";
    public const string MoonlightAndroid = "https://github.com/moonlight-stream/moonlight-android/releases/latest";
    public const string MoonlightApple = "https://apps.apple.com/app/moonlight-game-streaming/id1000551566";
    public const string MoonlightGuide = "https://github.com/moonlight-stream/moonlight-docs/wiki/Setup-Guide";

    public static ServiceControllerStatus? GetHostServiceStatus()
    {
        var serviceName = HostServiceName();
        using var serviceKey = Registry.LocalMachine.OpenSubKey(ServicesRegistry + serviceName);
        if (serviceKey is null) return null;
        using var service = new ServiceController(serviceName);
        return service.Status;
    }

    private static string HostServiceName()
    {
        using var integrated = Registry.LocalMachine.OpenSubKey(ServicesRegistry + LinkDeskHostServiceName);
        return integrated is null ? SunshineServiceName : LinkDeskHostServiceName;
    }

    public static async Task StopIntegratedHostAsync()
    {
        using var installed = Registry.LocalMachine.OpenSubKey(ServicesRegistry + LinkDeskHostServiceName);
        if (installed is null) return;
        using var host = new ServiceController(LinkDeskHostServiceName);
        if (host.Status != ServiceControllerStatus.Stopped)
            await SetServiceRunningAsync(LinkDeskHostServiceName, false);
    }

    public static Task SetHostServiceRunningAsync(bool start) => SetServiceRunningAsync(HostServiceName(), start);

    public static async Task EnsureHostServiceRunningAsync()
    {
        var serviceName = HostServiceName();
        using var service = new ServiceController(serviceName);
        var status = GetHostServiceStatus();
        if (status is null) throw new InvalidOperationException(T("尚未找到被控服务。请运行 LinkDesk 双角色安装包。"));
        if (status == ServiceControllerStatus.Running) return;
        if (status == ServiceControllerStatus.StartPending)
        {
            await Task.Run(() => service.WaitForStatus(ServiceControllerStatus.Running, TimeSpan.FromSeconds(12)));
            return;
        }
        if (status == ServiceControllerStatus.StopPending)
            await Task.Run(() => service.WaitForStatus(ServiceControllerStatus.Stopped, TimeSpan.FromSeconds(12)));
        await SetServiceRunningAsync(serviceName, start: true);
    }

    private static async Task SetServiceRunningAsync(string serviceName, bool start)
    {
        if (start && serviceName == LinkDeskHostServiceName)
        {
            using var legacy = Registry.LocalMachine.OpenSubKey(ServicesRegistry + SunshineServiceName);
            if (legacy is not null)
            {
                using var service = new ServiceController(SunshineServiceName);
                if (service.Status != ServiceControllerStatus.Stopped)
                    throw new InvalidOperationException(T("旧版被控服务正在占用串流端口。请先在 Windows 服务管理器中停止旧服务。"));
            }
        }
        var expected = start ? ServiceControllerStatus.Running : ServiceControllerStatus.Stopped;
        if (await Task.Run(() =>
        {
            using var service = new ServiceController(serviceName);
            try
            {
                if (service.Status != expected)
                {
                    if (start) service.Start();
                    else service.Stop(stopDependentServices: false);
                }
            }
            catch (InvalidOperationException error) when (error.InnerException is System.ComponentModel.Win32Exception { NativeErrorCode: 5 })
            {
                return false;
            }
            service.WaitForStatus(expected, TimeSpan.FromSeconds(12));
            return true;
        })) return;

        var info = new ProcessStartInfo(Path.Combine(Environment.SystemDirectory, "sc.exe"))
        {
            UseShellExecute = true,
            Verb = "runas",
            WindowStyle = ProcessWindowStyle.Hidden
        };
        info.ArgumentList.Add(start ? "start" : "stop");
        info.ArgumentList.Add(serviceName);
        using var process = Process.Start(info) ?? throw new InvalidOperationException(T("无法启动 Windows 服务管理工具。"));
        await process.WaitForExitAsync();
        if (process.ExitCode != 0)
            throw new InvalidOperationException(F("Windows 返回错误代码 {0}。请在 Windows 服务管理器中检查被控服务。", process.ExitCode));

        await Task.Run(() =>
        {
            using var service = new ServiceController(serviceName);
            service.WaitForStatus(expected, TimeSpan.FromSeconds(12));
        });
    }

    public static bool IsHostAddress(string value)
    {
        if (IPAddress.TryParse(value, out var ip))
            return ip.AddressFamily == AddressFamily.InterNetwork && ip.ToString() == value;

        return value.Length <= 253 && Regex.IsMatch(value,
            @"\A(?=.*[a-zA-Z])(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)*[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.?\z");
    }

    public static bool TryNormalizeDirectAddress(string value, out string address)
    {
        address = value.Trim();
        var isCode = address.StartsWith("LD6:", StringComparison.OrdinalIgnoreCase);
        if (isCode) address = address[4..].Trim();
        if (address.StartsWith('[') && address.EndsWith(']')) address = address[1..^1];
        if (!address.Contains('%') && IPAddress.TryParse(address, out var ip) &&
            ip.AddressFamily == AddressFamily.InterNetworkV6 && !ip.IsIPv6LinkLocal && !ip.IsIPv6Multicast)
        {
            address = ip.ToString();
            return !isCode || IsGlobalIPv6(ip);
        }
        return !isCode && IsHostAddress(address);
    }

    private static bool IsGlobalIPv6(IPAddress address) => address.AddressFamily == AddressFamily.InterNetworkV6 &&
        (address.GetAddressBytes()[0] & 0xe0) == 0x20;

    public static string? FindMoonlight(string? preferredPath)
    {
        if (File.Exists(preferredPath)) return preferredPath;
        var bundled = Path.Combine(AppContext.BaseDirectory, "stream", "LinkDeskStream.exe");
        if (File.Exists(bundled)) return bundled;

        foreach (var hive in new[] { Registry.CurrentUser, Registry.LocalMachine })
        {
            using var key = hive.OpenSubKey(@"Software\Microsoft\Windows\CurrentVersion\App Paths\Moonlight.exe");
            if (key?.GetValue(null) is string path && File.Exists(path)) return path;
        }

        foreach (var folder in new[] { Environment.SpecialFolder.ProgramFiles, Environment.SpecialFolder.ProgramFilesX86 })
        {
            var path = Path.Combine(Environment.GetFolderPath(folder), "Moonlight Game Streaming", "Moonlight.exe");
            if (File.Exists(path)) return path;
        }

        return null;
    }

    public static void Open(string destination)
    {
        using var process = Process.Start(new ProcessStartInfo(destination) { UseShellExecute = true });
    }

    public static void LaunchMoonlight(string path, params string[] args)
    {
        var start = new ProcessStartInfo(path) { WorkingDirectory = Path.GetDirectoryName(path)! };
        foreach (var argument in args) start.ArgumentList.Add(argument);
        DesktopStreams.Start(start);
    }

    public static string[] StreamArguments(RemoteDevice device, StreamPreset preset, bool desktopMouse, bool playAudioOnHost) =>
    [
        "stream", "--resolution", preset.Resolution, "--fps", preset.Fps, "--bitrate", preset.Bitrate,
        desktopMouse ? "--absolute-mouse" : "--no-absolute-mouse",
        playAudioOnHost ? "--audio-on-host" : "--no-audio-on-host", "--", device.Address, device.App
    ];

    public static async Task<ConnectionCheck> CheckHostAsync(string address)
    {
        using var client = new TcpClient();
        using var timeout = new CancellationTokenSource(TimeSpan.FromSeconds(3));
        var timer = Stopwatch.StartNew();
        var reachable = false;
        try
        {
            await client.ConnectAsync(address, 47989, timeout.Token);
            reachable = true;
        }
        catch (SocketException) { }
        catch (OperationCanceledException) { }

        timer.Stop();
        return new ConnectionCheck(reachable, timer.ElapsedMilliseconds);
    }

    public static bool TryMac(string value, out byte[] mac)
    {
        mac = [];
        if (!Regex.IsMatch(value, @"\A(?:[0-9a-fA-F]{12}|[0-9a-fA-F]{2}(?<sep>[:-])(?:[0-9a-fA-F]{2}\k<sep>){4}[0-9a-fA-F]{2})\z"))
            return false;

        mac = Convert.FromHexString(value.Replace(":", "").Replace("-", ""));
        return (mac[0] & 1) == 0 && mac.Any(part => part != 0);
    }

    public static async Task WakeAsync(RemoteDevice device)
    {
        if (!TryMac(device.Mac, out var mac)) throw new ArgumentException(T("请填写被控电脑网卡的 MAC 地址。"));
        var packet = new byte[102];
        Array.Fill(packet, (byte)255, 0, 6);
        for (var offset = 6; offset < packet.Length; offset += mac.Length) mac.CopyTo(packet, offset);

        using var udp = new UdpClient { EnableBroadcast = true };
        await udp.SendAsync(packet, new IPEndPoint(IPAddress.Parse(device.Broadcast), 9));
    }

    public static LocalAddress[] LocalAddresses() => NetworkInterface.GetAllNetworkInterfaces()
        .Where(adapter => adapter.OperationalStatus == OperationalStatus.Up && adapter.NetworkInterfaceType is not (NetworkInterfaceType.Loopback or NetworkInterfaceType.Tunnel or NetworkInterfaceType.Ppp)
            && adapter.GetPhysicalAddress().GetAddressBytes().Length > 0)
        .SelectMany(adapter =>
        {
            var configuration = adapter.GetIPProperties();
            var physical = adapter.NetworkInterfaceType == NetworkInterfaceType.Wireless80211 ||
                adapter.NetworkInterfaceType == NetworkInterfaceType.Ethernet && !adapter.Description.Contains("virtual", StringComparison.OrdinalIgnoreCase);
            return configuration.UnicastAddresses
                .Where(entry => IsGlobalIPv6(entry.Address) || entry.Address.AddressFamily == AddressFamily.InterNetwork &&
                    !IPAddress.IsLoopback(entry.Address) && entry.Address.GetAddressBytes() is not [169, 254, _, _])
                .Select(entry => new LocalAddress(entry.Address, adapter.Name,
                    configuration.GatewayAddresses.Any(gateway => gateway.Address.AddressFamily == entry.Address.AddressFamily &&
                        !gateway.Address.Equals(IPAddress.Any) && !gateway.Address.Equals(IPAddress.IPv6Any)), physical));
        })
        .OrderByDescending(address => address.HasGateway)
        .ThenByDescending(address => address.IsPhysical)
        .ThenByDescending(address => address.Address.AddressFamily == AddressFamily.InterNetwork)
        .Distinct().ToArray();
}
