namespace LinkDesk;

internal static class Program
{
    [STAThread]
    private static void Main(string[] args)
    {
        const string exitEvent = "LinkDesk.Desktop.ExitForUpdate";
        if (args is ["--exit-for-update"])
        {
            if (EventWaitHandle.TryOpenExisting(exitEvent, out var signal))
                using (signal) signal.Set();
            return;
        }
        ApplicationConfiguration.Initialize();
        UiText.Initialize();
        using var restore = new EventWaitHandle(false, EventResetMode.AutoReset, "LinkDesk.Desktop.Restore");
        using var instance = new Mutex(true, "LinkDesk.Desktop", out var firstInstance);
        if (!firstInstance)
        {
            restore.Set();
            return;
        }
        using var exit = new EventWaitHandle(false, EventResetMode.AutoReset, exitEvent);
        using var relay = new RelayConnections();
        var reopenSettings = false;
        do
        {
            var window = new MainWindow(relay, reopenSettings);
            var context = SynchronizationContext.Current ?? new WindowsFormsSynchronizationContext();
            RegisteredWaitHandle Watch(WaitHandle handle, Action action) =>
                ThreadPool.RegisterWaitForSingleObject(handle, (_, _) => context.Post(_ =>
                {
                    if (!window.IsDisposed && !window.Disposing) action();
                }, null), null, Timeout.Infinite, false);
            var activate = Watch(restore, window.RestoreFromTray);
            var update = Watch(exit, window.ExitForUpdate);
            try { Application.Run(window); }
            finally
            {
                activate.Unregister(null);
                update.Unregister(null);
                if (!window.IsDisposed) window.Dispose();
            }
            reopenSettings = window.ReopenForLanguage;
        }
        while (reopenSettings);
    }
}
