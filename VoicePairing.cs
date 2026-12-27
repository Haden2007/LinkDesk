using System.Security.Cryptography;
using System.Text;

namespace LinkDesk;

internal static class VoicePairing
{
    private static string Preference => Path.Combine(Environment.GetFolderPath(
        Environment.SpecialFolder.LocalApplicationData), "LinkDesk", "paired-voice.txt");

    internal static bool Enabled
    {
        get
        {
            try { return File.ReadAllText(Preference) == "on"; }
            catch (Exception e) when (e is FileNotFoundException or DirectoryNotFoundException) { return true; }
            catch (Exception e) when (e is IOException or UnauthorizedAccessException) { return false; }
        }
        set
        {
            Directory.CreateDirectory(Path.GetDirectoryName(Preference)!);
            File.WriteAllText(Preference, value ? "on" : "off");
        }
    }

    // The streaming client already owns one RSA identity per host. Never
    // enumerate profiles or send a key, certificate or reusable identifier.
    internal static string Sign(string? profile, byte[] challenge)
    {
        if (profile == null || challenge.Length != 32) return "";
        try
        {
            using var reader = File.OpenText(Path.Combine(profile, "LinkDesk", "LinkDesk.ini"));
            if (reader.BaseStream.Length > 8 * 1024 * 1024) return "";
            const string prefix = "key=\"@ByteArray(";
            if (reader.ReadLine()?.Trim() != "[General]") return "";
            while (reader.ReadLine() is { } line && !line.StartsWith('['))
            {
                if (!line.StartsWith(prefix, StringComparison.Ordinal) ||
                    !line.EndsWith(")\"", StringComparison.Ordinal) || line.Length > 8192) continue;
                using var key = RSA.Create();
                key.ImportFromPem(line[prefix.Length..^2].Replace("\\n", "\n").Replace("\\r", "\r"));
                if (key.KeySize is < 2048 or > 4096) return "";
                byte[] payload = [.. Encoding.ASCII.GetBytes("LinkDesk voice v1:"), .. challenge];
                return Convert.ToBase64String(key.SignData(payload, HashAlgorithmName.SHA256, RSASignaturePadding.Pkcs1));
            }
        }
        catch (Exception e) when (e is IOException or UnauthorizedAccessException or
            CryptographicException or ArgumentException or InvalidOperationException) { }
        return "";
    }
}
