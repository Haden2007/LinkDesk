using System.Globalization;
using System.Reflection;

namespace LinkDesk;

internal static class UiText
{
    public const string Chinese = "zh-CN";
    public const string English = "en";
    private static readonly string LanguageFile = Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "LinkDesk", "ui-language.txt");
    private static readonly Lazy<Dictionary<string, string>> EnglishText = new(LoadEnglishText);

    public static string Language { get; private set; } = Chinese;

    public static void Initialize()
    {
        try
        {
            if (File.Exists(LanguageFile)) Language = Normalize(File.ReadAllText(LanguageFile).Trim());
        }
        catch (Exception error) when (error is IOException or UnauthorizedAccessException) { }
        CultureInfo.CurrentUICulture = CultureInfo.GetCultureInfo(Language);
    }

    public static void ChangeLanguage(string language)
    {
        language = Normalize(language);
        if (Language == language) return;

        var directory = Path.GetDirectoryName(LanguageFile)!;
        Directory.CreateDirectory(directory);
        var temporary = Path.Combine(directory, Guid.NewGuid() + ".tmp");
        try
        {
            File.WriteAllText(temporary, language);
            File.Move(temporary, LanguageFile, overwrite: true);
        }
        finally { File.Delete(temporary); }

        Language = language;
        CultureInfo.CurrentUICulture = CultureInfo.GetCultureInfo(Language);
    }

    public static string T(string text) => Language == English && EnglishText.Value.TryGetValue(text, out var translation)
        ? translation : text;

    public static string F(string text, params object[] values) => string.Format(CultureInfo.CurrentCulture, T(text), values);

    private static string Normalize(string language) => language == English ? English : Chinese;

    private static Dictionary<string, string> LoadEnglishText()
    {
        using var stream = Assembly.GetExecutingAssembly().GetManifestResourceStream("LinkDesk.English")
            ?? throw new InvalidOperationException("The English translation resource is missing.");
        using var reader = new StreamReader(stream);
        var results = new Dictionary<string, string>(StringComparer.Ordinal);
        while (reader.ReadLine() is { } line)
        {
            if (line.Length == 0) continue;
            var separator = line.IndexOf('\t');
            if (separator < 1) throw new InvalidDataException("An English translation entry is missing its separator.");
            results.Add(line[..separator], line[(separator + 1)..]);
        }
        return results;
    }
}
