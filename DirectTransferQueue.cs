using System.Security.Cryptography;
using System.Text;
using System.Text.Json;

namespace LinkDesk;

internal enum DirectTransferKind { UploadFile, DownloadFile, UploadFolder, DownloadFolder, UploadFiles }
internal enum DirectTransferState { Waiting, Running, Verifying, Cancelling, Succeeded, Failed, Cancelled }

internal sealed class DirectTransferQueue
{
    internal sealed class Job(DirectTransferKind kind, string path, string[]? files = null)
    {
        public DirectTransferKind Kind { get; } = kind;
        public string Path { get; } = path;
        public string Command { get; } = kind switch
        {
            DirectTransferKind.UploadFile => JsonSerializer.Serialize(new { Upload = path }),
            DirectTransferKind.DownloadFile => JsonSerializer.Serialize(new { Download = path }),
            DirectTransferKind.UploadFolder => JsonSerializer.Serialize(new { UploadFolder = path }),
            DirectTransferKind.DownloadFolder => JsonSerializer.Serialize(new { DownloadFolder = path }),
            DirectTransferKind.UploadFiles => JsonSerializer.Serialize(new { UploadFiles = new { Name = path, Files = files } }),
            _ => throw new ArgumentOutOfRangeException(nameof(kind))
        };
        public bool IsFolder => Kind is DirectTransferKind.UploadFolder or DirectTransferKind.DownloadFolder or DirectTransferKind.UploadFiles;
        private string[]? Files { get; } = files;
        public DirectTransferState State { get; internal set; } = DirectTransferState.Waiting;
        public int Progress { get; internal set; }
        public string Message { get; internal set; } = "";

        internal bool Matches(Job other) =>
            Kind == other.Kind && (Files is { } items && other.Files is { } otherItems
                ? items.SequenceEqual(otherItems, StringComparer.OrdinalIgnoreCase)
                : string.Equals(Path, other.Path, StringComparison.OrdinalIgnoreCase));
    }

    private readonly List<Job> jobs = [];
    public IReadOnlyList<Job> Jobs => jobs;
    public Job? Active { get; private set; }
    public bool Paused { get; set; }

    public static string InvitationKey(string invitation) =>
        Convert.ToHexString(SHA256.HashData(Encoding.UTF8.GetBytes(invitation)));

    private bool AlreadyQueued(Job job) => jobs.Any(other =>
        (other.State == DirectTransferState.Waiting || ReferenceEquals(other, Active)) && other.Matches(job));

    public bool Enqueue(Job job)
    {
        if (AlreadyQueued(job)) return false;
        jobs.Add(job);
        return true;
    }

    public Job? StartNext()
    {
        if (Paused || Active is not null) return null;
        Active = jobs.FirstOrDefault(job => job.State == DirectTransferState.Waiting);
        if (Active is not null) Active.State = DirectTransferState.Running;
        return Active;
    }

    public bool BeginCancellation()
    {
        if (Active is not { State: DirectTransferState.Running } job) return false;
        job.State = DirectTransferState.Cancelling;
        return true;
    }

    public bool CancelWaiting(Job job)
    {
        if (job.State != DirectTransferState.Waiting || !jobs.Contains(job)) return false;
        job.State = DirectTransferState.Cancelled;
        return true;
    }

    public bool Retry(Job job)
    {
        if (job.State is not (DirectTransferState.Failed or DirectTransferState.Cancelled) ||
            AlreadyQueued(job) || !jobs.Remove(job)) return false;
        job.State = DirectTransferState.Waiting;
        job.Progress = 0;
        job.Message = "";
        jobs.Add(job);
        return true;
    }

    public void Finish(DirectTransferState result, string message)
    {
        if (Active is not { } job) return;
        job.State = result;
        job.Message = message;
        Active = null;
    }

    public void Interrupt()
    {
        if (Active is not { } job) return;
        job.State = job.State == DirectTransferState.Cancelling ?
            DirectTransferState.Cancelled : DirectTransferState.Waiting;
        job.Progress = 0;
        Active = null;
    }
}
