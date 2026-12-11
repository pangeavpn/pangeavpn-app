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

    /// <summary>
    /// PangeaCoreInit as the first call into the library: the call that loads
    /// it, which is when the Go runtime starts and reads GODEBUG.
    ///
    /// The x64 build on Windows on Arm runs under the x64 emulator, and there
    /// the Go runtime's asynchronous preemption (SuspendThread, then
    /// SetThreadContext on a thread that is running Go code) makes the
    /// emulator fail-fast the process inside xtajit64se.dll when the .NET
    /// runtime is in it too: exit code 0xC0000409 while the core is loading,
    /// before any window, and a process that then never goes away. So the
    /// runtime is started with asyncpreemptoff=1 there, and goroutines are
    /// preempted at function calls only. Native x64 and Arm64 are untouched.
    /// </summary>
    internal static void Start(string? version)
    {
        const string name = "GODEBUG";
        const string setting = "asyncpreemptoff=";
        var previous = Environment.GetEnvironmentVariable(name);
        var emulated = RuntimeInformation.ProcessArchitecture == Architecture.X64
            && RuntimeInformation.OSArchitecture == Architecture.Arm64;
        if (!emulated || (previous?.Contains(setting, StringComparison.Ordinal) ?? false))
        {
            PangeaCoreInit(version);
            return;
        }
        Environment.SetEnvironmentVariable(name, string.IsNullOrEmpty(previous) ? setting + "1" : $"{previous},{setting}1");
        try
        {
            // Returns once the runtime is up, so it has read the variable.
            PangeaCoreInit(version);
        }
        finally
        {
            // Not for the processes the core starts: a plain Go process, like
            // the daemon, has no .NET runtime in it and does not need this.
            Environment.SetEnvironmentVariable(name, previous);
        }
    }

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
