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
    private const int TrayKeySelectRepeatMs = 250;

    private readonly CoreClient core;
    private Window window = null!;
    private readonly DispatcherQueue ui;
    private IntPtr hwnd;
    // Calls on the window made before there is one: main.ts asks for the
    // displays and the tray before it creates the window, then configures it.
    private readonly List<Action> pendingWindowCalls = [];
    private bool attached;
    private bool shown;
    private bool destroying;
    private Task? beforeQuit;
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
    private bool frameless;
    private Win32.SubclassProc? frameProc;
    private long? lastTrayKeySelect;
    private bool notificationsRegistered;
    private bool quitting;

    /// <summary>A host for a window that is already open (the self-test).</summary>
    public HostService(CoreClient core, Window window)
        : this(core, window.DispatcherQueue)
    {
        shown = true;
        Attach(window);
    }

    /// <summary>
    /// A host listening before there is a window: main.ts's createWindow
    /// raises <see cref="WindowRequested"/>, and its calls on the window wait
    /// for <see cref="Attach"/>.
    /// </summary>
    public HostService(CoreClient core, DispatcherQueue ui)
    {
        this.core = core;
        this.ui = ui;

        // A hidden top-level window (not message-only: those miss broadcasts
        // such as WM_DISPLAYCHANGE and TaskbarCreated) owns the tray icon
        // and the hotkeys.
        wndProc = WndProc;
        var wc = new Win32.WNDCLASSEX
        {
            cbSize = Marshal.SizeOf<Win32.WNDCLASSEX>(),
            lpfnWndProc = Marshal.GetFunctionPointerForDelegate(wndProc),
            hInstance = Win32.GetModuleHandle(null),
            lpszClassName = MessageWindowClass,
        };
        Win32.RegisterClassEx(ref wc);
        messageWindow = Win32.CreateWindowEx(0, wc.lpszClassName, "PangeaVPN host", 0, 0, 0, 0, 0,
            IntPtr.Zero, IntPtr.Zero, wc.hInstance, IntPtr.Zero);
        // Explorer restarting drops every tray icon; it says so with this message.
        taskbarCreated = Win32.RegisterWindowMessage("TaskbarCreated");
        core.EventReceived += OnCoreEvent;
    }

    /// <summary>The class of the hidden window a second launch hands its arguments to.</summary>
    public const string MessageWindowClass = "PangeaVPNHost";

    // WM_COPYDATA's tag for a second launch's argv (JSON, UTF-8).
    private const int SecondInstanceTag = 0x50564e41;

    /// <summary>main.ts called createWindow and there is no window yet. Raised on the UI thread.</summary>
    public event Action? WindowRequested;

    /// <summary>The app's window: calls on it run from here on, those that waited first.</summary>
    public void Attach(Window window)
    {
        this.window = window;
        hwnd = WinRT.Interop.WindowNative.GetWindowHandle(window);
        attached = true;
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
        // main.ts decides what closing means (hide to the tray, or quit): the
        // window stays until it says destroyWindow or quits.
        window.AppWindow.Closing += (_, e) =>
        {
            if (!quitting && !destroying)
            {
                e.Cancel = true;
                Send("window.close");
            }
        };
        if (window.Content is UIElement root)
        {
            root.AddHandler(UIElement.KeyDownEvent, new Microsoft.UI.Xaml.Input.KeyEventHandler(OnKeyDown), true);
        }
        var pending = pendingWindowCalls.ToList();
        pendingWindowCalls.Clear();
        foreach (var call in pending)
        {
            call();
        }
    }

    /// <summary>
    /// Something asked to open a link in a new window: main.ts's
    /// setWindowOpenHandler decides (it opens safe links externally).
    /// </summary>
    public void RequestOpen(string url) => Send("window.open", new Dictionary<string, object?> { ["url"] = url });

    /// <summary>
    /// requestSingleInstanceLock: hands this launch's arguments to the
    /// instance already running, which reports them as "app.secondInstance".
    /// True when there was one, and this launch should exit.
    /// </summary>
    public static bool HandOff(string[] argv)
    {
        var other = Win32.FindWindow(MessageWindowClass, null);
        if (other == IntPtr.Zero)
        {
            return false;
        }
        var bytes = System.Text.Encoding.UTF8.GetBytes(JsonSerializer.Serialize(argv));
        var buffer = Marshal.AllocHGlobal(Math.Max(bytes.Length, 1));
        try
        {
            Marshal.Copy(bytes, 0, buffer, bytes.Length);
            var data = new Win32.COPYDATASTRUCT { dwData = SecondInstanceTag, cbData = bytes.Length, lpData = buffer };
            // The running instance shows its window: let it take the foreground.
            Win32.AllowSetForegroundWindow(-1);
            Win32.SendMessage(other, Win32.WM_COPYDATA, IntPtr.Zero, ref data);
        }
        finally
        {
            Marshal.FreeHGlobal(buffer);
        }
        return true;
    }

    private void OnSecondInstance(IntPtr lParam)
    {
        var data = Marshal.PtrToStructure<Win32.COPYDATASTRUCT>(lParam);
        if (data.dwData != SecondInstanceTag || data.cbData <= 0)
        {
            return;
        }
        var bytes = new byte[data.cbData];
        Marshal.Copy(data.lpData, bytes, 0, data.cbData);
        string[] argv;
        try
        {
            argv = JsonSerializer.Deserialize<string[]>(bytes) ?? [];
        }
        catch (JsonException)
        {
            return;
        }
        Send("app.secondInstance", new Dictionary<string, object?> { ["argv"] = argv });
    }

    private void OnKeyDown(object sender, Microsoft.UI.Xaml.Input.KeyRoutedEventArgs e)
    {
        static bool Down(Windows.System.VirtualKey k) =>
            Microsoft.UI.Input.InputKeyboardSource.GetKeyStateForCurrentThread(k)
                .HasFlag(Windows.UI.Core.CoreVirtualKeyStates.Down);
        var shift = Down(Windows.System.VirtualKey.Shift);
        // before-input-event's input: its type, and KeyboardEvent.key's
        // spelling of a letter ("h", or "H" with Shift).
        var key = e.Key.ToString();
        if (e.Key is >= Windows.System.VirtualKey.A and <= Windows.System.VirtualKey.Z && !shift)
        {
            key = key.ToLowerInvariant();
        }
        Send("window.key", new Dictionary<string, object?>
        {
            ["type"] = "keyDown",
            ["key"] = key,
            ["control"] = Down(Windows.System.VirtualKey.Control),
            ["shift"] = shift,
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
        var args = call.TryGetProperty("args", out var a) ? a.Clone() : default;
        if (method == "locale")
        {
            // Answered here, off the UI thread: the UI thread may be waiting
            // on the presenter's first tree, which waits on this.
            Reply(id, System.Globalization.CultureInfo.CurrentUICulture.Name, null);
            return;
        }
        calls.Enqueue(() =>
        {
            if (!attached && WindowCalls.Contains(method))
            {
                Before(id, method, args);
                return;
            }
            _ = Answer(id, method, args);
        });
        CallWaiting.Set();
        ui.TryEnqueue(RunWaitingCalls);
    }

    // The core's calls, in the order they came, until the UI thread takes them.
    private readonly System.Collections.Concurrent.ConcurrentQueue<Action> calls = new();

    /// <summary>Set when a call from the core is waiting for the UI thread.</summary>
    public AutoResetEvent CallWaiting { get; } = new(false);

    /// <summary>
    /// Answers the calls that are waiting. On the UI thread, which does this
    /// from its queue, and also while it waits for the presenter's first
    /// tree (<see cref="UiSession.Start"/>): main.ts asks the host several
    /// things right after createWindow and waits for each answer, and until
    /// it has them it cannot answer the page, whose answer is what the first
    /// tree waits for. Left unanswered, every start stood still for the
    /// whole two seconds that wait allows.
    /// </summary>
    public void RunWaitingCalls()
    {
        while (calls.TryDequeue(out var call))
        {
            try
            {
                call();
            }
            catch (Exception ex)
            {
                UiLog.Write($"host: a call failed: {ex}");
            }
        }
    }

    // Where the window will be, in DIPs, while it is not there yet.
    private (int X, int Y)? pendingPosition;

    /// <summary>
    /// A call on the window before it exists. The setters wait for it; the
    /// two questions are answered from what was asked for, since main.ts
    /// asks them on its loop right after createWindow (showMainWindow), and
    /// the window waits on that loop for the presenter's first tree.
    /// </summary>
    private void Before(ulong id, string method, JsonElement args)
    {
        switch (method)
        {
            case "windowState":
                Reply(id, new { exists = true, visible = false, focused = false, minimized = false }, null);
                return;
            case "windowPosition":
                var (x, y) = pendingPosition ?? (0, 0);
                Reply(id, new { x, y }, null);
                return;
            case "createWindow":
                pendingPosition = RequestedPosition(Arg(args, 0));
                break;
            case "setWindowPosition":
                pendingPosition = (Arg(args, 0).GetInt32(), Arg(args, 1).GetInt32());
                break;
            case "setWindowBounds":
                pendingPosition = (Arg(args, 0).GetProperty("x").GetInt32(), Arg(args, 0).GetProperty("y").GetInt32());
                break;
        }
        pendingWindowCalls.Add(() => _ = Answer(id, method, args));
        if (method == "createWindow")
        {
            WindowRequested?.Invoke();
        }
    }

    // createWindow's x and y, or centred on the primary display's work area.
    private static (int, int)? RequestedPosition(JsonElement o)
    {
        if (o.TryGetProperty("x", out var x) && o.TryGetProperty("y", out var y))
        {
            return (x.GetInt32(), y.GetInt32());
        }
        if (Displays().FirstOrDefault(d => d.Primary) is not { } primary)
        {
            return null;
        }
        var area = JsonSerializer.SerializeToElement(primary.Json).GetProperty("workArea");
        var w = o.TryGetProperty("width", out var wv) ? wv.GetInt32() : 0;
        var h = o.TryGetProperty("height", out var hv) ? hv.GetInt32() : 0;
        return (area.GetProperty("x").GetInt32() + (area.GetProperty("width").GetInt32() - w) / 2,
            area.GetProperty("y").GetInt32() + (area.GetProperty("height").GetInt32() - h) / 2);
    }

    // The calls that need the window itself.
    private static readonly HashSet<string> WindowCalls =
    [
        "createWindow", "setWindowBounds", "setWindowPosition", "windowPosition", "setWindowOpacity",
        "showWindow", "hideWindow", "focusWindow", "restoreWindow", "windowState", "destroyWindow",
        "installSecurityGuards", "focusApp", "showOpenDialog",
    ];

    private async Task Answer(ulong id, string method, JsonElement args)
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
        Reply(id, result, error);
    }

    private void Reply(ulong id, object? result, string? error)
    {
        if (id == 0)
        {
            return;
        }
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
            case "showWindow": ShowWindow(); return null;
            case "hideWindow": window.AppWindow.Hide(); return null;
            case "focusWindow": ShowWindow(); window.Activate(); Win32.SetForegroundWindow(hwnd); return null;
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
            case "focusApp": ShowWindow(); window.Activate(); return null;
            case "quit": await Quit(); return null;
            case "relaunch": await Relaunch(Arg(args, 0)); return null;
            case "setDockVisible":
            case "setDockIcon": return null;
            case "dockVisible": return false;
            // macOS's login item; on Windows the core keeps the Run key itself.
            case "setOpenAtLogin": return null;
            case "openAtLogin":
            case "openedAtLogin": return false;
            // Windows has no global menu bar; the core sends null here anyway.
            case "setApplicationMenu": return null;
            case "destroyWindow": DestroyWindow(); return null;
            case "installSecurityGuards": InstallSecurityGuards(); return null;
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
        SetFrameless(!B("frame"));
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

    /// <summary>
    /// frame: false, as Chromium made it: the window keeps a frame style, so
    /// Windows still gives it its shadow (and, on Windows 11, round corners
    /// and a hairline), but all of it is client area. SetBorderAndTitleBar
    /// alone leaves a dialog frame around the content: 3px a side at 150%,
    /// taken out of the 640x440, with a white line along its inner edge.
    /// </summary>
    private void SetFrameless(bool on)
    {
        if (on == frameless)
        {
            return;
        }
        frameless = on;
        if (frameProc is null)
        {
            frameProc = FrameProc;
            Win32.SetWindowSubclass(hwnd, frameProc, FrameSubclassId, IntPtr.Zero);
        }
        // Has Windows work the client area out again.
        Win32.SetWindowPos(hwnd, IntPtr.Zero, 0, 0, 0, 0,
            Win32.SWP_NOMOVE | Win32.SWP_NOSIZE | Win32.SWP_NOZORDER | Win32.SWP_NOACTIVATE | Win32.SWP_FRAMECHANGED);
    }

    private static readonly IntPtr FrameSubclassId = 1;

    private IntPtr FrameProc(IntPtr h, int msg, IntPtr wParam, IntPtr lParam, IntPtr id, IntPtr data)
    {
        // Answered without touching the rectangle: the client area is the window's.
        if (msg == Win32.WM_NCCALCSIZE && frameless)
        {
            return IntPtr.Zero;
        }
        return Win32.DefSubclassProc(h, msg, wParam, lParam);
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

    /// <summary>BrowserWindow.show: the window is first shown by activating it.</summary>
    private void ShowWindow()
    {
        if (!shown)
        {
            shown = true;
            window.Activate();
            return;
        }
        window.AppWindow.Show();
    }

    /// <summary>BrowserWindow.destroy: closes the window without asking main.ts again.</summary>
    private void DestroyWindow()
    {
        destroying = true;
        window.Close();
    }

    /// <summary>
    /// main.ts's web-contents lockdown. There is no web page here: the
    /// window draws native controls from the presenter's tree, so there is
    /// nothing that could navigate, embed a webview, ask for a permission
    /// (camera, notifications, ...) or meet a certificate error, and so
    /// nothing for those guards to deny. What is left is new windows: no
    /// control opens one itself; a link goes to the core as "window.open"
    /// {url} (<see cref="RequestOpen"/>) and main.ts decides, as its
    /// setWindowOpenHandler did. Hyperlinks in the views carry no
    /// NavigateUri for the same reason: their clicks go to the presenter.
    /// </summary>
    private static void InstallSecurityGuards() =>
        UiLog.Write("host: security guards: no web content; links go to main.ts as window.open");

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
        if (quitting)
        {
            trayGone.TrySetResult();
        }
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
            // NOTIFYICON_VERSION_4: the event is in lParam's low word. One
            // click is three of them, WM_LBUTTONDOWN, WM_LBUTTONUP and
            // NIN_SELECT (on Windows 11 a key press or an accessibility
            // tool's invoke is the same three), and "click" is the first,
            // as it was Electron's. A double click's second press is
            // WM_LBUTTONDBLCLK: Electron's "double-click", which main.ts
            // does not listen for.
            switch ((int)(lParam.ToInt64() & 0xFFFF))
            {
                case Win32.WM_LBUTTONDOWN:
                    Send("tray.click");
                    break;
                case Win32.NIN_KEYSELECT:
                    // The keyboard, where the shell does not report it as
                    // a click. Enter is reported twice, Space once.
                    var now = Environment.TickCount64;
                    if (lastTrayKeySelect is not { } last || now - last > TrayKeySelectRepeatMs)
                    {
                        Send("tray.click");
                    }
                    lastTrayKeySelect = now;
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
            case Win32.WM_COPYDATA:
                OnSecondInstance(lParam);
                return 1;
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

    /// <summary>
    /// app.quit: "before-quit" first (main.ts stops the tray polling and
    /// drops the tray), then the app goes. main.ts never cancels it; it is
    /// waited on for up to 3s. As in Electron on Windows, a logoff or
    /// shutdown ends the app without it.
    /// </summary>
    private async Task Quit()
    {
        if (beforeQuit is null)
        {
            quitting = true;
            beforeQuit = BeforeQuit();
        }
        await beforeQuit;
        RemoveTray();
        Application.Current.Exit();
    }

    private async Task BeforeQuit()
    {
        UiLog.Write("host: before-quit");
        // host.event is queued on the core's loop; with a tray, main.ts's
        // handler ends by destroying it, which says the handler ran.
        var hadTray = trayAdded;
        var cap = Task.Delay(3000);
        try
        {
            await Task.WhenAny(core.CallAsync("host.event", new Dictionary<string, object?> { ["kind"] = "app.beforeQuit" }), cap);
        }
        catch (Exception ex)
        {
            UiLog.Write($"host: before-quit failed: {ex.Message}");
        }
        if (hadTray)
        {
            await Task.WhenAny(trayGone.Task, cap);
        }
    }

    private readonly TaskCompletionSource trayGone = new(TaskCreationOptions.RunContinuationsAsynchronously);

    private async Task Relaunch(JsonElement args)
    {
        var argv = args.ValueKind == JsonValueKind.Array ? args.EnumerateArray().Select(a => a.GetString() ?? "") : [];
        var start = new ProcessStartInfo(Environment.ProcessPath!) { UseShellExecute = false };
        foreach (var a in argv)
        {
            start.ArgumentList.Add(a);
        }
        Process.Start(start);
        await Quit();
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
        if (frameProc is not null)
        {
            Win32.RemoveWindowSubclass(hwnd, frameProc, FrameSubclassId);
        }
        Win32.DestroyWindow(messageWindow);
    }
}
