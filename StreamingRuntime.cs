using System.Diagnostics;
using System.Reflection.PortableExecutable;

namespace LinkDesk;

// This manifest is also consumed by the installer. Check the files without
// executing any DLLs, changing the search path or opening a native window.
internal static class StreamingRuntime
{
    internal static readonly string[] Requirements = LoadRequirements();

    private static string[] LoadRequirements()
    {
        using var reader = new StreamReader(typeof(StreamingRuntime).Assembly
            .GetManifestResourceStream("LinkDesk.StreamingRuntime")!);
        return reader.ReadToEnd().Split('\n', StringSplitOptions.RemoveEmptyEntries | StringSplitOptions.TrimEntries);
    }

    internal static (int Major, int Minor)? Read(string path)
    {
        try
        {
            using var file = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.Read | FileShare.Delete);
            if (file.Length == 0) return null;
            bool library = path.EndsWith(".dll", StringComparison.OrdinalIgnoreCase);
            if (!library && !path.EndsWith(".exe", StringComparison.OrdinalIgnoreCase)) return (0, 0);
            using var pe = new PEReader(file);
            var headers = pe.PEHeaders;
            if (headers.CoffHeader.Machine != Machine.Amd64 || headers.IsDll != library ||
                headers.PEHeader is not { Magic: PEMagic.PE32Plus } || headers.SectionHeaders.Length == 0 ||
                (headers.CoffHeader.Characteristics & Characteristics.ExecutableImage) == 0 ||
                headers.SectionHeaders.Any(section => section.SizeOfRawData > 0 &&
                    (long)section.PointerToRawData + section.SizeOfRawData > file.Length)) return null;
            if (!library) return (0, 0);
            var info = FileVersionInfo.GetVersionInfo(path);
            return (info.ProductMajorPart, info.ProductMinorPart);
        }
        catch (Exception ex) when (ex is IOException or UnauthorizedAccessException or BadImageFormatException or
                                   System.ComponentModel.Win32Exception or ArgumentException or OverflowException)
        {
            return null;
        }
    }

    internal static string? FirstIssue(Func<string, (int Major, int Minor)?> read)
    {
        var qt = read("Qt6Core.dll");
        if (qt?.Major != 6) return "Qt6Core.dll";
        bool Valid(string name)
        {
            if (name == "Qt6Core.dll") return true;
            var version = read(name);
            if (version == null) return false;
            if (name.StartsWith("Qt6", StringComparison.Ordinal) ||
                name.StartsWith(@"platforms\", StringComparison.Ordinal) ||
                name.StartsWith(@"tls\", StringComparison.Ordinal)) return version == qt;
            if (name.StartsWith("SDL2", StringComparison.Ordinal)) return version.Value.Major == 2;
            if (name.StartsWith("SDL3", StringComparison.Ordinal)) return version.Value.Major == 3;
            return true;
        }

        return Requirements.FirstOrDefault(line => !line.Split('|').Any(Valid));
    }
}
