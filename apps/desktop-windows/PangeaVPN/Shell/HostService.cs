using System.Diagnostics;
using System.Runtime.InteropServices;
using System.Text.Json;
using Microsoft.UI.Dispatching;
using Microsoft.UI.Windowing;
using Microsoft.UI.Xaml;
using Microsoft.Windows.AppNotifications;
using Microsoft.Windows.AppNotifications.Builder;
using PangeaVPN.Core;
using Windows.Graphics;
using Windows.Storage.Pickers;

namespace PangeaVPN.Shell;

/// <summary>
/// Carries out desktopcore/host's calls on Windows: what Electron's
/// BrowserWindow, Tray, Menu, Notification, globalShortcut, dialog, shell
/// and app did for main.ts. Calls arrive as "host.call" core events; those
/// with an id are answered with "host.reply". What Windows does on its own
/// (tray clicks, focus, hotkeys, resume) goes back as "host.event".
///
/// Coordinates cross in DIPs, as Electron's did: a display's DIP rectangle
/// is its physical rectangle over its scale.
/// </summary>
public sealed class HostService : IDisposable
{
    private const int TrayCallback = Win32.WM_APP + 1;
    private const int TrayId = 1;

    private readonly CoreClient core;
    private readonly Window window;
    private readonly DispatcherQueue ui;
    private readonly IntPtr hwnd;
    private readonly Win32.WndProc wndProc;
    private readonly IntPtr messageWindow;
    private readonly int taskbarCreated;
    private readonly Dictionary<string, int> hotkeys = new(StringComparer.OrdinalIgnoreCase);
    private readonly Dictionary<int, string> hotkeyNames = [];
    private int nextHotkeyId = 1;

    private bool trayAdded;
    private IntPtr trayIcon;
    private string trayTip = "";
    private List<(string Id, string Label, bool Enabled, bool Separator)> trayMenu = [];
    private bool layered;
    private bool notificationsRegistered;
    private bool quitting;

    public HostService(CoreClient core, Window window)
    {
        this.core = core;
        this.window = window;
        ui = window.DispatcherQueue;
        hwnd = WinRT.Interop.WindowNative.GetWindowHandle(window);

        // A hidden top-level window (not message-only: those miss broadcasts
        // such as WM_DISPLAYCHANGE and TaskbarCreated) owns the tray icon
        // and the hotkeys.
        wndProc = WndProc;
        var wc = new Win32.WNDCLASSEX
        {
            cbSize = Marshal.SizeOf<Win32.WNDCLASSEX>(),
            lpfnWndProc = Marshal.GetFunctionPointerForDelegate(wndProc),
            hInstance = Win32.GetModuleHandle(null),
            lpszClassName = "PangeaVPNHost",
        };
        Win32.RegisterClassEx(ref wc);
        messageWindow = Win32.CreateWindowEx(0, wc.lpszClassName, "PangeaVPN host", 0, 0, 0, 0, 0,
            IntPtr.Zero, IntPtr.Zero, wc.hInstance, IntPtr.Zero);
        // Explorer restarting drops every tray icon; it says so with this message.
        taskbarCreated = Win32.RegisterWindowMessage("TaskbarCreated");

        window.Activated += (_, e) =>
            Send(e.WindowActivationState == WindowActivationState.Deactivated ? "window.blur" : "window.focus");
        window.AppWindow.Changed += (_, e) =>
        {
            if (e.DidVisibilityChange)
            {
                Send(window.AppWindow.IsVisible ? "window.show" : "window.hide");
            }
            if (e.DidPositionChange)
            {
                Send("window.move");
            }
        };
        // main.ts decides what closing means (hide to the tray, or quit).
        window.AppWindow.Closing += (_, e) =>
        {
            if (!quitting)
            {
                e.Cancel = true;
                Send("window.close");
            }
        };
        if (window.Content is UIElement root)
        {
            root.AddHandler(UIElement.KeyDownEvent, new Microsoft.UI.Xaml.Input.KeyEventHandler(OnKeyDown), true);
        }

        core.EventReceived += OnCoreEvent;
    }

    private void OnKeyDown(object sender, Microsoft.UI.Xaml.Input.KeyRoutedEventArgs e)
    {
        static bool Down(Windows.System.VirtualKey k) =>
            Microsoft.UI.Input.InputKeyboardSource.GetKeyStateForCurrentThread(k)
                .HasFlag(Windows.UI.Core.CoreVirtualKeyStates.Down);
        Send("window.key", new Dictionary<string, object?>
        {
            ["key"] = e.Key.ToString(),
            ["control"] = Down(Windows.System.VirtualKey.Control),
            ["shift"] = Down(Windows.System.VirtualKey.Shift),
            ["alt"] = Down(Windows.System.VirtualKey.Menu),
            ["meta"] = Down(Windows.System.VirtualKey.LeftWindows) || Down(Windows.System.VirtualKey.RightWindows),
        });
    }

    private void OnCoreEvent(CoreEvent ev)
    {
        if (ev.Type != "host.call")
        {
            return;
        }
        var call = ev.Data;
        var id = call.TryGetProperty("id", out var idEl) ? idEl.GetUInt64() : 0;
        var method = call.GetProperty("method").GetString() ?? "";
        var args = call.TryGetProperty("args", out var a) ? a : default;
        ui.TryEnqueue(async () =>
        {
            object? result = null;
            string? error = null;
            try
            {
                result = await Run(method, args);
            }
            catch (Exception ex)
            {
                error = ex.Message;
                UiLog.Write($"host: {method} failed: {ex.Message}");
            }
            if (id != 0)
            {
                var reply = new Dictionary<string, object?> { ["id"] = id };
                if (error is not null)
                {
                    reply["error"] = error;
                }
                else
                {
                    reply["result"] = result;
                }
                _ = core.CallAsync("host.reply", reply);
            }
        });
    }

    private static JsonElement Arg(JsonElement args, int i) =>
        args.ValueKind == JsonValueKind.Array && i < args.GetArrayLength() ? args[i] : default;

    private static string Str(JsonElement args, int i) => Arg(args, i) is { ValueKind: JsonValueKind.String } s ? s.GetString()! : "";

    /// <summary>Runs one call as if it came from the core (HostSelfTest).</summary>
    internal Task<object?> RunForTest(string method, string argsJson) =>
        Run(method, JsonDocument.Parse(argsJson).RootElement.Clone());

    private async Task<object?> Run(string method, JsonElement args)
    {
        switch (method)
        {
            case "createWindow": CreateWindow(Arg(args, 0)); return null;
            case "setWindowBounds": SetBounds(Arg(args, 0)); return null;
            case "setWindowPosition": Move(Arg(args, 0).GetInt32(), Arg(args, 1).GetInt32()); return null;
            case "windowPosition": return WindowPosition();
            case "setWindowOpacity": SetOpacity(Arg(args, 0).GetDouble()); return null;
            case "showWindow": window.AppWindow.Show(); return null;
            case "hideWindow": window.AppWindow.Hide(); return null;
            case "focusWindow": window.Activate(); Win32.SetForegroundWindow(hwnd); return null;
            case "restoreWindow": (window.AppWindow.Presenter as OverlappedPresenter)?.Restore(); return null;
            case "windowState": return WindowState();
            case "setVisibleOnAllWorkspaces": return null;
            case "cursorScreenPoint": return CursorPoint();
            case "primaryDisplay": return Displays().FirstOrDefault(d => d.Primary)?.Json;
            case "allDisplays": return Displays().Select(d => d.Json).ToList();
            case "createTray": SetTray(Str(args, 0), Str(args, 1)); return null;
            case "setTrayImage": SetTray(Str(args, 0), null); return null;
            case "setTrayToolTip": SetTray(null, Str(args, 0)); return null;
            case "setTrayMenu": SetTrayMenu(Arg(args, 0)); return null;
            case "trayBounds": return TrayBounds();
            case "destroyTray": RemoveTray(); return null;
            case "notificationsSupported": return AppNotificationManager.IsSupported();
            case "showNotification": Notify(Arg(args, 0)); return null;
            case "registerShortcut": return RegisterShortcut(Str(args, 0));
            case "unregisterShortcut": UnregisterShortcut(Str(args, 0)); return null;
            case "isShortcutRegistered": return hotkeys.ContainsKey(Str(args, 0));
            case "showOpenDialog": return await OpenDialog(Arg(args, 0));
            case "openExternal": await OpenExternal(Str(args, 0)); return null;
            case "openPath": return OpenPath(Str(args, 0));
            case "readShortcutLink": return ShellLink.Read(Str(args, 0));
            case "fileIcon": return await FileIcons.DataUrl(Str(args, 0), Str(args, 1));
            case "locale": return System.Globalization.CultureInfo.CurrentUICulture.Name;
            case "setAppUserModelId": Win32.SetCurrentProcessExplicitAppUserModelID(Str(args, 0)); return null;
            case "focusApp": window.Activate(); return null;
            case "quit": Quit(); return null;
            case "relaunch": Relaunch(Arg(args, 0)); return null;
            case "setDockVisible":
            case "setDockIcon": return null;
            case "dockVisible": return false;
            // macOS's login item; on Windows the core keeps the Run key itself.
            case "setOpenAtLogin": return null;
            case "openAtLogin":
            case "openedAtLogin": return false;
            // Windows has no global menu bar; the core sends null here anyway.
            case "setApplicationMenu": return null;
            // TODO(main process): close the window for good; apply the web-contents
            // lockdown (deny new windows as "window.open" {url}, block navigation off
            // the app's pages, deny permissions and certificate errors).
            case "destroyWindow":
            case "installSecurityGuards": return null;
        }
        throw new InvalidOperationException($"unknown host call {method}");
    }

    private void Send(string kind, Dictionary<string, object?>? data = null) =>
        _ = core.CallAsync("host.event", new Dictionary<string, object?> { ["kind"] = kind, ["data"] = data });

    // --- BrowserWindow -------------------------------------------------

    private double WindowScale => Win32.GetDpiForWindow(hwnd) / 96.0;

    private void CreateWindow(JsonElement o)
    {
        bool B(string name) => o.TryGetProperty(name, out var v) && v.ValueKind == JsonValueKind.True;
        var w = o.GetProperty("width").GetInt32();
        var h = o.GetProperty("height").GetInt32();
        var aw = window.AppWindow;
        if (aw.Presenter is OverlappedPresenter p)
        {
            p.IsResizable = B("resizable");
            p.IsMaximizable = false;
            p.IsAlwaysOnTop = B("alwaysOnTop");
            p.SetBorderAndTitleBar(B("frame"), B("frame"));
        }
        aw.IsShownInSwitchers = !B("skipTaskbar");
        var s = WindowScale;
        var size = new SizeInt32((int)Math.Round(w * s), (int)Math.Round(h * s));
        if (B("useContentSize"))
        {
            aw.ResizeClient(size);
        }
        else
        {
            aw.Resize(size);
        }
        if (o.TryGetProperty("x", out var x) && o.TryGetProperty("y", out var y))
        {
            Move(x.GetInt32(), y.GetInt32());
        }
        else if (B("center"))
        {
            var area = DisplayArea.GetFromWindowId(aw.Id, DisplayAreaFallback.Nearest).WorkArea;
            aw.Move(new PointInt32(area.X + (area.Width - aw.Size.Width) / 2, area.Y + (area.Height - aw.Size.Height) / 2));
        }
        if (o.TryGetProperty("iconPath", out var icon) && icon.GetString() is { Length: > 0 } path && File.Exists(path))
        {
            aw.SetIcon(path);
        }
    }

    private void SetBounds(JsonElement r)
    {
        var s = Win32.ScaleAt(new Win32.POINT { X = r.GetProperty("x").GetInt32(), Y = r.GetProperty("y").GetInt32() });
        window.AppWindow.MoveAndResize(new RectInt32(
            (int)Math.Round(r.GetProperty("x").GetInt32() * s),
            (int)Math.Round(r.GetProperty("y").GetInt32() * s),
            (int)Math.Round(r.GetProperty("width").GetInt32() * WindowScale),
            (int)Math.Round(r.GetProperty("height").GetInt32() * WindowScale)));
    }

    private void Move(int x, int y)
    {
        var s = Win32.ScaleAt(new Win32.POINT { X = x, Y = y });
        window.AppWindow.Move(new PointInt32((int)Math.Round(x * s), (int)Math.Round(y * s)));
    }

    private object WindowPosition()
    {
        var p = window.AppWindow.Position;
        var s = Win32.ScaleAt(new Win32.POINT { X = p.X, Y = p.Y });
        return new { x = (int)Math.Round(p.X / s), y = (int)Math.Round(p.Y / s) };
    }

    /// <summary>setOpacity: a layered window's constant alpha, as Electron used on Windows.</summary>
    private void SetOpacity(double opacity)
    {
        if (!layered)
        {
            Win32.SetWindowLong(hwnd, Win32.GWL_EXSTYLE, Win32.GetWindowLong(hwnd, Win32.GWL_EXSTYLE) | Win32.WS_EX_LAYERED);
            layered = true;
        }
        Win32.SetLayeredWindowAttributes(hwnd, 0, (byte)Math.Round(Math.Clamp(opacity, 0, 1) * 255), Win32.LWA_ALPHA);
    }

    private object WindowState()
    {
        var aw = window.AppWindow;
        return new
        {
            exists = true,
            visible = aw.IsVisible,
            focused = Win32.GetForegroundWindow() == hwnd,
            minimized = (aw.Presenter as OverlappedPresenter)?.State == OverlappedPresenterState.Minimized,
        };
    }

    // --- screen --------------------------------------------------------

    private static object CursorPoint()
    {
        Win32.GetCursorPos(out var p);
        var s = Win32.ScaleAt(p);
        return new { x = (int)Math.Round(p.X / s), y = (int)Math.Round(p.Y / s) };
    }

    private sealed record DisplayInfo(bool Primary, object Json);

    private static List<DisplayInfo> Displays()
    {
        var list = new List<DisplayInfo>();
        Win32.EnumDisplayMonitors(IntPtr.Zero, IntPtr.Zero, (IntPtr mon, IntPtr _, ref Win32.RECT _, IntPtr _) =>
        {
            var info = new Win32.MONITORINFOEX { cbSize = Marshal.SizeOf<Win32.MONITORINFOEX>() };
            Win32.GetMonitorInfo(mon, ref info);
            var scale = Win32.GetDpiForMonitor(mon, 0, out var dpi, out _) == 0 ? dpi / 96.0 : 1;
            object Dip(Win32.RECT r) => new
            {
                x = (int)Math.Round(r.Left / scale),
                y = (int)Math.Round(r.Top / scale),
                width = (int)Math.Round((r.Right - r.Left) / scale),
                height = (int)Math.Round((r.Bottom - r.Top) / scale),
            };
            list.Add(new DisplayInfo((info.dwFlags & 1) != 0, new
            {
                id = (long)mon,
                bounds = Dip(info.rcMonitor),
                workArea = Dip(info.rcWork),
                scaleFactor = scale,
            }));
            return true;
        }, IntPtr.Zero);
        return list;
    }

    // --- Tray ------------------------------------------------------------

    private Win32.NOTIFYICONDATA TrayData() => new()
    {
        cbSize = Marshal.SizeOf<Win32.NOTIFYICONDATA>(),
        hWnd = messageWindow,
        uID = TrayId,
        uFlags = Win32.NIF_MESSAGE | Win32.NIF_ICON | Win32.NIF_TIP | Win32.NIF_SHOWTIP,
        uCallbackMessage = TrayCallback,
        hIcon = trayIcon,
        szTip = trayTip.Length > 127 ? trayTip[..127] : trayTip,
        szInfo = "",
        szInfoTitle = "",
    };

    private void SetTray(string? iconPath, string? tip)
    {
        if (iconPath is not null)
        {
            var icon = Win32.LoadImage(IntPtr.Zero, iconPath, Win32.IMAGE_ICON, 0, 0, Win32.LR_LOADFROMFILE | Win32.LR_DEFAULTSIZE);
            if (icon == IntPtr.Zero)
            {
                throw new FileNotFoundException("tray icon did not load", iconPath);
            }
            if (trayIcon != IntPtr.Zero)
            {
                Win32.DestroyIcon(trayIcon);
            }
            trayIcon = icon;
        }
        if (tip is not null)
        {
            trayTip = tip;
        }
        var data = TrayData();
        if (!trayAdded)
        {
            trayAdded = Win32.Shell_NotifyIcon(Win32.NIM_ADD, ref data);
            data.uVersion = Win32.NOTIFYICON_VERSION_4;
            Win32.Shell_NotifyIcon(Win32.NIM_SETVERSION, ref data);
        }
        else
        {
            Win32.Shell_NotifyIcon(Win32.NIM_MODIFY, ref data);
        }
    }

    private void RemoveTray()
    {
        if (!trayAdded)
        {
            return;
        }
        var data = TrayData();
        Win32.Shell_NotifyIcon(Win32.NIM_DELETE, ref data);
        trayAdded = false;
    }

    private void SetTrayMenu(JsonElement items)
    {
        trayMenu = items.EnumerateArray().Select(i => (
            i.TryGetProperty("id", out var id) ? id.GetString() ?? "" : "",
            i.TryGetProperty("label", out var l) ? l.GetString() ?? "" : "",
            i.TryGetProperty("enabled", out var e) && e.GetBoolean(),
            i.TryGetProperty("separator", out var s) && s.GetBoolean())).ToList();
    }

    private object TrayBounds()
    {
        var id = new Win32.NOTIFYICONIDENTIFIER { cbSize = Marshal.SizeOf<Win32.NOTIFYICONIDENTIFIER>(), hWnd = messageWindow, uID = TrayId };
        if (Win32.Shell_NotifyIconGetRect(ref id, out var r) != 0)
        {
            return new { x = 0, y = 0, width = 0, height = 0 };
        }
        var s = Win32.ScaleAt(new Win32.POINT { X = r.Left, Y = r.Top });
        return new
        {
            x = (int)Math.Round(r.Left / s),
            y = (int)Math.Round(r.Top / s),
            width = (int)Math.Round((r.Right - r.Left) / s),
            height = (int)Math.Round((r.Bottom - r.Top) / s),
        };
    }

    /// <summary>Electron's tray: a left click is "click"; a right click opens the context menu.</summary>
    private void ShowTrayMenu()
    {
        if (trayMenu.Count == 0)
        {
            return;
        }
        var menu = Win32.CreatePopupMenu();
        for (var i = 0; i < trayMenu.Count; i++)
        {
            var item = trayMenu[i];
            if (item.Separator)
            {
                Win32.AppendMenu(menu, Win32.MF_SEPARATOR, IntPtr.Zero, null);
                continue;
            }
            Win32.AppendMenu(menu, Win32.MF_STRING | (item.Enabled ? 0 : Win32.MF_GRAYED), i + 1, item.Label);
        }
        Win32.GetCursorPos(out var p);
        // Without the foreground the menu would not close on a click elsewhere.
        Win32.SetForegroundWindow(messageWindow);
        var chosen = Win32.TrackPopupMenuEx(menu, Win32.TPM_RETURNCMD | Win32.TPM_RIGHTBUTTON | Win32.TPM_NONOTIFY, p.X, p.Y, messageWindow, IntPtr.Zero);
        Win32.PostMessage(messageWindow, Win32.WM_NULL, IntPtr.Zero, IntPtr.Zero);
        Win32.DestroyMenu(menu);
        if (chosen > 0 && chosen <= trayMenu.Count)
        {
            Send("tray.menu", new Dictionary<string, object?> { ["id"] = trayMenu[chosen - 1].Id });
        }
    }

    private IntPtr WndProc(IntPtr h, int msg, IntPtr wParam, IntPtr lParam)
    {
        if (msg == TrayCallback)
        {
            // NOTIFYICON_VERSION_4: the event is in lParam's low word.
            switch ((int)(lParam.ToInt64() & 0xFFFF))
            {
                case Win32.WM_LBUTTONUP:
                case Win32.NIN_SELECT:
                case Win32.NIN_KEYSELECT:
                    Send("tray.click");
                    break;
                case Win32.WM_CONTEXTMENU:
                    ShowTrayMenu();
                    break;
            }
            return IntPtr.Zero;
        }
        if (msg == taskbarCreated && trayAdded)
        {
            trayAdded = false;
            SetTray(null, null);
            return IntPtr.Zero;
        }
        switch (msg)
        {
            case Win32.WM_HOTKEY:
                if (hotkeyNames.TryGetValue(wParam.ToInt32(), out var accel))
                {
                    Send("shortcut", new Dictionary<string, object?> { ["accelerator"] = accel });
                }
                return IntPtr.Zero;
            case Win32.WM_DISPLAYCHANGE:
            case Win32.WM_DPICHANGED:
                Send("screen.changed");
                break;
            case Win32.WM_POWERBROADCAST:
                if (wParam.ToInt32() == Win32.PBT_APMSUSPEND)
                {
                    Send("power.suspend");
                }
                else if (wParam.ToInt32() == Win32.PBT_APMRESUMEAUTOMATIC)
                {
                    Send("power.resume");
                }
                return 1;
        }
        return Win32.DefWindowProc(h, msg, wParam, lParam);
    }

    // --- globalShortcut --------------------------------------------------

    private bool RegisterShortcut(string accelerator)
    {
        if (hotkeys.ContainsKey(accelerator))
        {
            return false;
        }
        if (!Accelerator.TryParse(accelerator, out var mods, out var vk))
        {
            return false;
        }
        var id = nextHotkeyId++;
        if (!Win32.RegisterHotKey(messageWindow, id, mods | Win32.MOD_NOREPEAT, vk))
        {
            return false;
        }
        hotkeys[accelerator] = id;
        hotkeyNames[id] = accelerator;
        return true;
    }

    private void UnregisterShortcut(string accelerator)
    {
        if (hotkeys.Remove(accelerator, out var id))
        {
            Win32.UnregisterHotKey(messageWindow, id);
            hotkeyNames.Remove(id);
        }
    }

    // --- Notification ----------------------------------------------------

    private void Notify(JsonElement n)
    {
        if (!notificationsRegistered)
        {
            AppNotificationManager.Default.NotificationInvoked += (_, e) =>
            {
                if (e.Arguments.TryGetValue("id", out var id))
                {
                    Send("notification.click", new Dictionary<string, object?> { ["id"] = id });
                }
            };
            AppNotificationManager.Default.Register();
            notificationsRegistered = true;
        }
        var builder = new AppNotificationBuilder()
            .AddArgument("id", n.GetProperty("id").GetString() ?? "")
            .AddText(n.GetProperty("title").GetString() ?? "")
            .AddText(n.GetProperty("body").GetString() ?? "");
        if (n.TryGetProperty("silent", out var silent) && silent.GetBoolean())
        {
            builder.MuteAudio();
        }
        AppNotificationManager.Default.Show(builder.BuildNotification());
    }

    // --- dialog and shell --------------------------------------------------

    private async Task<object> OpenDialog(JsonElement o)
    {
        var props = o.TryGetProperty("properties", out var p) ? p.EnumerateArray().Select(x => x.GetString()).ToHashSet() : [];
        if (props.Contains("openDirectory") && !props.Contains("openFile"))
        {
            var folders = new FolderPicker();
            WinRT.Interop.InitializeWithWindow.Initialize(folders, hwnd);
            folders.FileTypeFilter.Add("*");
            var folder = await folders.PickSingleFolderAsync();
            return new { canceled = folder is null, filePaths = folder is null ? Array.Empty<string>() : [folder.Path] };
        }
        var files = new FileOpenPicker();
        WinRT.Interop.InitializeWithWindow.Initialize(files, hwnd);
        var any = true;
        if (o.TryGetProperty("filters", out var filters))
        {
            foreach (var f in filters.EnumerateArray())
            {
                foreach (var ext in f.GetProperty("extensions").EnumerateArray())
                {
                    var e = ext.GetString() ?? "*";
                    files.FileTypeFilter.Add(e == "*" ? "*" : "." + e);
                    any = false;
                }
            }
        }
        if (any)
        {
            files.FileTypeFilter.Add("*");
        }
        var file = await files.PickSingleFileAsync();
        return new { canceled = file is null, filePaths = file is null ? Array.Empty<string>() : [file.Path] };
    }

    private static async Task OpenExternal(string url)
    {
        if (!await Windows.System.Launcher.LaunchUriAsync(new Uri(url)))
        {
            throw new InvalidOperationException("Failed to open: " + url);
        }
    }

    private static string OpenPath(string path)
    {
        try
        {
            Process.Start(new ProcessStartInfo(path) { UseShellExecute = true });
            return "";
        }
        catch (Exception ex)
        {
            return ex.Message;
        }
    }

    // --- app ---------------------------------------------------------------

    private void Quit()
    {
        quitting = true;
        RemoveTray();
        Application.Current.Exit();
    }

    private void Relaunch(JsonElement args)
    {
        var argv = args.ValueKind == JsonValueKind.Array ? args.EnumerateArray().Select(a => a.GetString() ?? "") : [];
        var start = new ProcessStartInfo(Environment.ProcessPath!) { UseShellExecute = false };
        foreach (var a in argv)
        {
            start.ArgumentList.Add(a);
        }
        Process.Start(start);
        Quit();
    }

    public void Dispose()
    {
        core.EventReceived -= OnCoreEvent;
        RemoveTray();
        foreach (var id in hotkeys.Values)
        {
            Win32.UnregisterHotKey(messageWindow, id);
        }
        if (trayIcon != IntPtr.Zero)
        {
            Win32.DestroyIcon(trayIcon);
        }
        Win32.DestroyWindow(messageWindow);
    }
}
