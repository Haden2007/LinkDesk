using System.Text;
using static LinkDesk.UiText;

namespace LinkDesk;

// An absent preference is valid for pre-toggle installations. File.Exists
// also returns false for certain access errors, which must never opt in.
internal enum InvitationPreference { Unavailable, Missing, Enabled, Disabled }

internal readonly record struct InvitationSettings(InvitationPreference Preference, bool HasProfile)
{
    internal bool Available => Preference != InvitationPreference.Unavailable;
    internal bool KeepByDefault => Preference is InvitationPreference.Missing or InvitationPreference.Enabled;
    internal bool CanRestore => HasProfile && KeepByDefault;

    internal void EnsureAvailable()
    {
        if (!Available) throw new InvitationStore.Unavailable();
    }
}

internal sealed class InvitationStore(string profilePath, string preferencePath)
{
    internal sealed class Unavailable() : InvalidOperationException(
        T("无法读取邀请设置。请检查文件权限、占用或损坏情况，再点「重新读取」。"));

    private static FileStream? OpenExisting(string path)
    {
        try { return File.Open(path, FileMode.Open, FileAccess.Read, FileShare.Read | FileShare.Delete); }
        catch (FileNotFoundException) { return null; }
        catch (DirectoryNotFoundException) { return null; }
    }

    internal InvitationSettings Read()
    {
        try
        {
            using var preference = OpenExisting(preferencePath);
            var choice = InvitationPreference.Missing;
            if (preference != null)
            {
                if (preference.Length is 0 or > 32) return default;
                using var reader = new StreamReader(preference, new UTF8Encoding(false, true));
                choice = reader.ReadToEnd().Trim() switch
                {
                    "1" => InvitationPreference.Enabled,
                    "0" => InvitationPreference.Disabled,
                    _ => InvitationPreference.Unavailable
                };
                if (choice == InvitationPreference.Unavailable) return default;
            }
            // Check access only. The helper is the sole reader of the
            // protected invitation and verifies its contents before use.
            using var profile = OpenExisting(profilePath);
            return new(choice, profile != null);
        }
        catch (Exception error) when (error is IOException or UnauthorizedAccessException or
            System.Security.SecurityException or DecoderFallbackException) { return default; }
    }

    internal void PrepareNew(InvitationSettings expected, bool enabled)
    {
        var current = Read();
        current.EnsureAvailable();
        if (current != expected)
            throw new InvalidOperationException(T("邀请设置已更改，请确认后重试。"));
        if (current.HasProfile)
        {
            // A temporary invite must not reactivate a disabled profile.
            if (!enabled && current.Preference == InvitationPreference.Disabled) return;
            throw new InvalidOperationException(T("邀请设置已更改，请确认后重试。"));
        }
        WriteChoice(current.Preference, enabled);
    }

    internal void Revoke()
    {
        var current = Read();
        current.EnsureAvailable();
        WriteChoice(current.Preference, false);
        if (current.HasProfile) File.Delete(profilePath);
    }

    private void WriteChoice(InvitationPreference previous, bool enabled)
    {
        if (previous == (enabled ? InvitationPreference.Enabled : InvitationPreference.Disabled)) return;
        // A failed write cannot leave an existing preference truncated.
        Directory.CreateDirectory(Path.GetDirectoryName(preferencePath)!);
        string temp = preferencePath + "." + Guid.NewGuid().ToString("N") + ".tmp";
        try
        {
            File.WriteAllText(temp, enabled ? "1" : "0");
            if (previous == InvitationPreference.Missing) File.Move(temp, preferencePath);
            else File.Replace(temp, preferencePath, null);
        }
        finally { File.Delete(temp); }
    }
}
