namespace LinkDesk;

internal static class Program
{
    [STAThread]
    private static void Main(string[] args)
    {
        const string exitEvent = "LinkDesk.Desktop.ExitForUpdate";
        if (args is ["--exit-for-update"])
        {
            try
            {
                if (EventWaitHandle.TryOpenExisting(exitEvent, out var signal))
                    using (signal) signal.Set();
            }
            catch (Exception ex) when (ex is UnauthorizedAccessException or System.Security.SecurityException or
                WaitHandleCannotBeOpenedException or IOException)
            {
                // The installer still waits for the existing process and will
                // abort before starting MSI if that process cannot be signaled.
                Environment.ExitCode = 5;
            }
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
            // Unregister does not cancel an already queued pool callback. During
            // a language switch or an update, the old UI thread can have lost
            // its marshaling window before that callback tries to post.
            int closing = 0;
            window.FormClosed += (_, _) => Interlocked.Exchange(ref closing, 1);
            RegisteredWaitHandle Watch(WaitHandle handle, Action action) =>
                ThreadPool.RegisterWaitForSingleObject(handle, (_, _) =>
                {
                    if (Volatile.Read(ref closing) != 0) return;
                    try
                    {
                        context.Post(_ =>
                        {
                            if (Volatile.Read(ref closing) == 0 && !window.IsDisposed && !window.Disposing) action();
                        }, null);
                    }
                    catch (Exception ex) when (Volatile.Read(ref closing) != 0 &&
                        ex is InvalidOperationException or System.ComponentModel.InvalidAsynchronousStateException)
                    {
                        // The old form is closed. Do not replay requests on a new form.
                    }
                }, null, Timeout.Infinite, false);
            var activate = Watch(restore, window.RestoreFromTray);
            var update = Watch(exit, window.RequestUpdateExit);
            try { Application.Run(window); }
            finally
            {
                Interlocked.Exchange(ref closing, 1);
                activate.Unregister(null);
                update.Unregister(null);
                if (!window.IsDisposed) window.Dispose();
            }
            reopenSettings = window.ReopenForLanguage;
        }
        while (reopenSettings);
    }
}
