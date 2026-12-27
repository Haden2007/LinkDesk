using static LinkDesk.UiText;

namespace LinkDesk;

internal enum InvitationPhase
{
    Idle, Preparing, Offered, Connected, Network, Coordinator, Busy, Denied,
    Retrying, Failed, NeedsApproval, SettingsUnavailable, Revoked
}

// One instance per main window. Only the UI thread changes state. This holds
// no invitation code, profile, voice grant or file/clipboard permissions.
internal sealed class InvitationRecovery(TimeProvider? time = null)
{
    private static readonly int[] BackoffSeconds = [2, 8, 30];
    private readonly TimeProvider clock = time ?? TimeProvider.System;
    private CancellationTokenSource? waiting;
    private bool waitIssued;
    private long? healthySince;
    private int retries;

    internal InvitationPhase Phase { get; private set; }
    internal int RetrySeconds { get; private set; }
    internal string? RejectionNotice { get; private set; }
    internal bool RevocationPending { get; private set; }
    internal bool RegistrationBlocked => Phase is InvitationPhase.Denied or InvitationPhase.Busy;
    internal bool NeedsAttention => Phase is InvitationPhase.Failed or
        InvitationPhase.NeedsApproval or InvitationPhase.SettingsUnavailable;

    private void CancelWait()
    {
        var old = waiting;
        waiting = null;
        waitIssued = false;
        old?.Cancel();
        RetrySeconds = 0;
    }

    internal void Begin(bool retry = false)
    {
        CancelWait();
        if (!retry) retries = 0;
        healthySince = null;
        RejectionNotice = null;
        RevocationPending = false;
        Phase = InvitationPhase.Preparing;
    }

    internal void Stop(bool revoked = false)
    {
        CancelWait();
        healthySince = null;
        retries = 0;
        RejectionNotice = null;
        RevocationPending = false;
        Phase = revoked ? InvitationPhase.Revoked : InvitationPhase.Idle;
    }

    internal void RevokeFailed(Exception error)
    {
        Failed(error, false);
        RevocationPending = true;
    }

    // Re-reading after a failed revoke must not offer to resume the very
    // invitation the user asked to retire. No automatic removal on retry.
    internal string? ReconcileRevocation(InvitationSettings settings)
    {
        if (!RevocationPending) return null;
        if (!settings.Available)
            return T("已停止本次接收。旧邀请可能在下次启动恢复，请检查文件权限和占用情况后重新读取并撤销。");
        if (settings.HasProfile)
            return T("已停止本次接收，旧邀请仍在。请检查文件权限后再次点击「撤销邀请」。");
        Stop(revoked: true);
        return Notice;
    }

    internal void Observe(string state, string value)
    {
        if (NeedsAttention || Phase is InvitationPhase.Idle or InvitationPhase.Revoked or InvitationPhase.Retrying)
            return;
        var next = state switch
        {
            "connected" => InvitationPhase.Connected,
            "offer" => InvitationPhase.Offered,
            "waitingNetwork" => value switch
            {
                "denied" => InvitationPhase.Denied,
                "busy" => InvitationPhase.Busy,
                "coordinator" => InvitationPhase.Coordinator,
                _ => InvitationPhase.Network
            },
            _ => Phase
        };
        if (next == Phase) return;
        CancelWait();
        if (next is InvitationPhase.Connected or InvitationPhase.Offered)
            healthySince ??= clock.GetTimestamp();
        else healthySince = null;
        Phase = next;
    }

    // The helper already retries waitingNetwork. Never launch a second copy
    // or shorten coordinator throttling. Only a lost helper may be restarted.
    internal bool Failed(Exception error, bool canResume)
    {
        CancelWait();
        bool restartingAllowed = Phase is InvitationPhase.Preparing or InvitationPhase.Offered or
            InvitationPhase.Connected or InvitationPhase.Network or InvitationPhase.Coordinator;
        if (healthySince is long start && clock.GetElapsedTime(start) >= TimeSpan.FromMinutes(1))
            retries = 0;
        healthySince = null;
        // Only locally generated strings may reach the tray or the main
        // window. Keep the last rejection when a throttled helper exits.
        RejectionNotice = error switch
        {
            DirectConnection.Rejected rejection => rejection.Message,
            DirectConnection.Interrupted when Phase == InvitationPhase.Denied => T("邀请登记被拒，请检查信令设置。"),
            DirectConnection.Interrupted when Phase == InvitationPhase.Busy => T("邀请服务繁忙，请稍后重试。"),
            _ => null
        };
        Phase = error switch
        {
            RemoteConnections.HostApprovalRequired => InvitationPhase.NeedsApproval,
            InvitationStore.Unavailable => InvitationPhase.SettingsUnavailable,
            _ => InvitationPhase.Failed
        };
        if (!canResume || !restartingAllowed || error is not DirectConnection.Interrupted ||
            retries >= BackoffSeconds.Length) return false;
        RetrySeconds = BackoffSeconds[retries++];
        Phase = InvitationPhase.Retrying;
        return true;
    }

    internal async Task<bool> WaitAsync(CancellationToken lifetime,
        Func<TimeSpan, CancellationToken, Task>? delay = null)
    {
        if (Phase != InvitationPhase.Retrying || waitIssued || lifetime.IsCancellationRequested)
            return false;
        waitIssued = true;
        using var current = CancellationTokenSource.CreateLinkedTokenSource(lifetime);
        waiting = current;
        try
        {
            await (delay ?? Task.Delay)(TimeSpan.FromSeconds(RetrySeconds), current.Token);
            return ReferenceEquals(waiting, current) && !current.IsCancellationRequested;
        }
        catch (OperationCanceledException) when (current.IsCancellationRequested) { return false; }
        finally { if (ReferenceEquals(waiting, current)) waiting = null; }
    }

    internal string? Notice => RevocationPending ? T("旧邀请撤销未完成，请打开「邀请连接」。") : Phase switch
    {
        InvitationPhase.Preparing => T("正在准备邀请…"),
        InvitationPhase.Network => T("正在等待网络恢复…"),
        InvitationPhase.Coordinator => T("正在重新连接邀请服务…"),
        InvitationPhase.Busy => T("邀请服务繁忙，稍后自动重试。"),
        InvitationPhase.Denied => T("邀请登记被拒，请检查信令设置。"),
        InvitationPhase.Retrying => F("邀请已中断，{0} 秒后重试。", RetrySeconds),
        InvitationPhase.NeedsApproval => T("恢复邀请需要确认，请打开「邀请连接」。"),
        InvitationPhase.SettingsUnavailable => T("无法读取邀请设置，请打开「邀请连接」重试。"),
        InvitationPhase.Failed => RejectionNotice ?? T("邀请不可用，请打开「邀请连接」查看。"),
        InvitationPhase.Revoked => T("邀请已撤销。"),
        _ => null
    };

    internal (string Text, bool Ready) Describe(string? serviceNotice, bool? streamReady)
    {
        if (serviceNotice != null && !NeedsAttention)
            return (serviceNotice, false);
        if (Notice is { } notice) return (notice, false);
        if (streamReady == null) return (T("正在检查串流服务…"), false);
        if (streamReady == false) return (T("串流未就绪，正在重试…"), false);
        return Phase switch
        {
            InvitationPhase.Offered => (T("可以接收连接"), true),
            InvitationPhase.Connected => (T("设备已连接"), true),
            _ => (T("串流已就绪，可创建邀请。"), false)
        };
    }
}
