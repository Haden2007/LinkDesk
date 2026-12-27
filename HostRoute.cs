using System.Net;
using System.Net.NetworkInformation;

namespace LinkDesk;

// The file is local to the protected installation. It contains neither an
// address nor a user-selected port. Keep the two tunnel helpers in sync.
internal static class HostRoute
{
    internal const int StandardBase = 47989;
    internal static int ReadBase() => ReadBase(Path.Combine(AppContext.BaseDirectory, "host", "linkdesk-stream.port"));

    internal static int ReadBase(string path)
    {
        try
        {
            using var file = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.Read | FileShare.Delete);
            Span<byte> bytes = stackalloc byte[5];
            if (file.Length == bytes.Length && file.ReadAtLeast(bytes, bytes.Length, throwOnEndOfStream: false) == bytes.Length)
            {
                if (bytes.SequenceEqual("47989"u8)) return StandardBase;
                if (bytes.SequenceEqual("42989"u8)) return 42989;
                if (bytes.SequenceEqual("40989"u8)) return 40989;
                if (bytes.SequenceEqual("31989"u8)) return 31989;
                if (bytes.SequenceEqual("29989"u8)) return 29989;
            }
            throw new InvalidDataException("Invalid LinkDesk local route.");
        }
        catch (FileNotFoundException) { return StandardBase; }
        catch (DirectoryNotFoundException) { return StandardBase; }
    }

    // ServiceController reports the wrapper as Running even during a restart
    // loop. Only declare readiness once HTTP, HTTPS and RTSP are listening.
    // Do not connect to RTSP just to check it: that can disrupt a real session.
    internal static bool Ready(int port, IEnumerable<IPEndPoint> listeners)
    {
        var mask = 0;
        foreach (var ep in listeners)
        {
            bool local = ep.Address.Equals(IPAddress.Loopback);
            if (!local && (port != StandardBase ||
                (!ep.Address.Equals(IPAddress.Any) && !ep.Address.Equals(IPAddress.IPv6Any)))) continue;
            mask |= (ep.Port - port) switch { -5 => 1, 0 => 2, 21 => 4, _ => 0 };
        }
        return mask == 7;
    }

    internal static bool IsReady()
    {
        try
        {
            return Ready(ReadBase(), IPGlobalProperties.GetIPGlobalProperties().GetActiveTcpListeners());
        }
        catch (Exception ex) when (ex is NetworkInformationException or IOException or InvalidDataException or
                                   UnauthorizedAccessException or System.Net.Sockets.SocketException)
        {
            return false;
        }
    }
}
