using System.ComponentModel;
using System.ServiceProcess;
using static LinkDesk.UiText;

namespace LinkDesk;

// This runs only when the user chooses Check this PC. Do not probe the remote
// device, open a stream, collect credentials, or try to start a service here.
internal static class LocalDiagnostics
{
    private static readonly string[] Components =
    [
        @"stream\LinkDeskStream.exe", @"direct\LinkDeskDirect.exe", @"direct\LinkDeskIroh.exe",
        @"host\sunshine.exe", @"host\tools\LinkDeskHostService.exe"
    ];

    internal static string Inspect() => Inspect(
        path => StreamingRuntime.Read(Path.Combine(AppContext.BaseDirectory, path)),
        RemoteConnections.GetHostServiceStatus, HostRoute.IsReady);

    internal static string Inspect(Func<string, (int Major, int Minor)?> read,
        Func<ServiceControllerStatus?> service, Func<bool> ready)
    {
        var missing = Components.FirstOrDefault(path => read(path) == null)
            ?? StreamingRuntime.FirstIssue(name => read(Path.Combine("stream", name)));
        string files = missing == null ? T("串流和直连组件检查通过。") :
            F("请修复安装。缺失或不兼容的组件为 {0}。", missing.Replace("|", " / "));
        string reception;
        try
        {
            reception = service() switch
            {
                null => T("被控服务未安装"),
                ServiceControllerStatus.Stopped => T("已暂停接收连接"),
                ServiceControllerStatus.Running => ready() ?
                    T("被控服务已就绪。") :
                    T("服务已启动，串流端口尚未就绪。稍后再检查，若仍失败请修复安装。"),
                _ => T("被控服务正在切换")
            };
        }
        catch (Exception ex) when (ex is Win32Exception or InvalidOperationException or
            UnauthorizedAccessException or IOException or System.Security.SecurityException)
        {
            reception = T("无法读取被控服务状态。");
        }
        return files + Environment.NewLine + reception;
    }
}
