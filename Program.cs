using static LinkDesk.UiText;

namespace LinkDesk;

internal static class Program
{
    [STAThread]
    private static void Main()
    {
        ApplicationConfiguration.Initialize();
        UiText.Initialize();
        using var instance = new Mutex(true, "LinkDesk.Desktop", out var firstInstance);
        if (!firstInstance)
        {
            MessageBox.Show(T("LinkDesk 已在运行。"), T("LinkDesk 远程"));
            return;
        }
        using var relay = new RelayConnections();
        var reopenSettings = false;
        do
        {
            using var window = new MainWindow(relay, reopenSettings);
            Application.Run(window);
            reopenSettings = window.ReopenForLanguage;
        }
        while (reopenSettings);
    }
}
