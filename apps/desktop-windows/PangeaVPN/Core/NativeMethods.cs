using System.Runtime.InteropServices;

namespace PangeaVPN.Core;

/// <summary>
/// The C ABI of daemon/cmd/pangeacore. Every IntPtr it returns is a malloc'd
/// UTF-8 string that must go back through <see cref="PangeaCoreFree"/>.
/// </summary>
internal static partial class NativeMethods
{
    private const string Lib = "pangeacore";

    [LibraryImport(Lib, StringMarshalling = StringMarshalling.Utf8)]
    internal static partial void PangeaCoreInit(string? version);

    [LibraryImport(Lib, StringMarshalling = StringMarshalling.Utf8)]
    internal static partial IntPtr PangeaCoreCall(string method, string? args);

    [LibraryImport(Lib)]
    internal static partial IntPtr PangeaCoreNextEvent(int timeoutMs);

    [LibraryImport(Lib)]
    internal static partial void PangeaCoreFree(IntPtr p);

    [LibraryImport(Lib)]
    internal static partial void PangeaCoreShutdown();

    /// <summary>Copies a returned string into managed memory and frees it.</summary>
    internal static string? TakeString(IntPtr p)
    {
        if (p == IntPtr.Zero)
        {
            return null;
        }
        try
        {
            return Marshal.PtrToStringUTF8(p);
        }
        finally
        {
            PangeaCoreFree(p);
        }
    }
}
