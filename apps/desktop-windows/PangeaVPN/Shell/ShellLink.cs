using System.Runtime.InteropServices;
using System.Runtime.InteropServices.ComTypes;
using System.Text;

namespace PangeaVPN.Shell;

/// <summary>shell.readShortcutLink: a .lnk's target, working directory and arguments.</summary>
internal static class ShellLink
{
    [ComImport, Guid("00021401-0000-0000-C000-000000000046")]
    private class CShellLink;

    [ComImport, InterfaceType(ComInterfaceType.InterfaceIsIUnknown), Guid("000214F9-0000-0000-C000-000000000046")]
    private interface IShellLinkW
    {
        void GetPath([Out, MarshalAs(UnmanagedType.LPWStr)] StringBuilder file, int cch, IntPtr findData, uint flags);
        void GetIDList(out IntPtr idl);
        void SetIDList(IntPtr idl);
        void GetDescription([Out, MarshalAs(UnmanagedType.LPWStr)] StringBuilder name, int cch);
        void SetDescription([MarshalAs(UnmanagedType.LPWStr)] string name);
        void GetWorkingDirectory([Out, MarshalAs(UnmanagedType.LPWStr)] StringBuilder dir, int cch);
        void SetWorkingDirectory([MarshalAs(UnmanagedType.LPWStr)] string dir);
        void GetArguments([Out, MarshalAs(UnmanagedType.LPWStr)] StringBuilder args, int cch);
        void SetArguments([MarshalAs(UnmanagedType.LPWStr)] string args);
        void GetHotkey(out short hotkey);
        void SetHotkey(short hotkey);
        void GetShowCmd(out int cmd);
        void SetShowCmd(int cmd);
        void GetIconLocation([Out, MarshalAs(UnmanagedType.LPWStr)] StringBuilder path, int cch, out int icon);
        void SetIconLocation([MarshalAs(UnmanagedType.LPWStr)] string path, int icon);
        void SetRelativePath([MarshalAs(UnmanagedType.LPWStr)] string path, uint reserved);
        void Resolve(IntPtr hwnd, uint flags);
        void SetPath([MarshalAs(UnmanagedType.LPWStr)] string file);
    }

    public static object Read(string path)
    {
        var link = (IShellLinkW)new CShellLink();
        try
        {
            // STGM_READ.
            ((IPersistFile)link).Load(path, 0);
            var target = new StringBuilder(32768);
            // SLGP_RAWPATH keeps environment variables unexpanded, like Electron.
            link.GetPath(target, target.Capacity, IntPtr.Zero, 0x4);
            var cwd = new StringBuilder(32768);
            link.GetWorkingDirectory(cwd, cwd.Capacity);
            var args = new StringBuilder(32768);
            link.GetArguments(args, args.Capacity);
            return new { target = target.ToString(), cwd = cwd.ToString(), args = args.ToString() };
        }
        finally
        {
            Marshal.ReleaseComObject(link);
        }
    }
}
