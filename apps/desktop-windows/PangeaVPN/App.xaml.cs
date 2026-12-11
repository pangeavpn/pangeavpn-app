using Microsoft.UI.Xaml;
using PangeaVPN.Core;
using PangeaVPN.Theme;

namespace PangeaVPN;

public partial class App : Application
{
    private MainWindow? window;
    private CoreClient? core;
    private Shell.HostService? host;
    private Shell.PresenterShell? presenter;

    public App()
    {
        UiLog.Write("app: starting");
        UnhandledException += OnUnhandledException;
        AppDomain.CurrentDomain.UnhandledException += (_, e) => UiLog.Write($"app: domain unhandled {e.ExceptionObject}");
        InitializeComponent();
    }

#if DEBUG
    private DispatcherTimer? throwTimer;
#endif

    // When the last few unhandled exceptions were survived.
    private readonly Queue<long> survived = new();
    private const int SurvivedBurst = 5;
    private const long SurvivedWindowMs = 10_000;

    /// <summary>
    /// An exception nothing caught, raised on the UI thread (a click handler,
    /// a patch being drawn). The Electron window lived through a script
    /// error: the page logged it and carried on, and the tunnel, the tray
    /// and the kill switch were never the window's to lose. So once the
    /// window exists, the exception is logged and the app stays up; the
    /// next patch redraws what was being drawn. Before there is a window
    /// there is nothing to stay up for, and a run of them one after another
    /// means it cannot recover: both end the app, as before.
    /// </summary>
    private void OnUnhandledException(object sender, Microsoft.UI.Xaml.UnhandledExceptionEventArgs e)
    {
        var now = Environment.TickCount64;
        while (survived.Count > 0 && now - survived.Peek() > SurvivedWindowMs)
        {
            survived.Dequeue();
        }
        var stay = window is not null && survived.Count < SurvivedBurst;
        UiLog.Write($"app: unhandled ({(stay ? "carrying on" : "ending")}) {e.Exception}");
        if (stay)
        {
            survived.Enqueue(now);
            e.Handled = true;
        }
    }

    protected override void OnLaunched(LaunchActivatedEventArgs args)
    {
        try
        {
            var version = AppVersion();
            UiLog.Write($"app: loading core, version {version}");
            core = new CoreClient(version);
            UiLog.Write("app: core loaded, opening window");
            var argv = Environment.GetCommandLineArgs();
            // --preview=<query> (or --ui-preview=<query>): the presenter on the
            // Go mock bridge, the query the renderer's preview server takes.
            // The host self-test runs over a preview window too.
            var preview = PreviewQuery(argv)
                ?? (argv.Any(a => a.StartsWith("--host-selftest=", StringComparison.Ordinal)) ? "" : null);
            if (preview is null)
            {
                StartMain(argv);
                return;
            }
            // The window is built in the language, theme and accent the
            // presenter's first tree has.
            presenter = new Shell.PresenterShell(core, Microsoft.UI.Dispatching.DispatcherQueue.GetForCurrentThread(), preview);
            BuildWindow();
            window!.Closed += (_, _) =>
            {
                presenter?.Dispose();
                core.Dispose();
            };
            presenter.Attach(window);
            window.Activate();
            LayoutDump.Schedule(window, Environment.GetCommandLineArgs());
#if DEBUG
            // --throw-test: an exception on the UI thread a second in, to see
            // the app live through it (debug builds only).
            if (argv.Contains("--throw-test"))
            {
                throwTimer = new DispatcherTimer { Interval = TimeSpan.FromMilliseconds(1000) };
                throwTimer.Tick += (_, _) =>
                {
                    throwTimer!.Stop();
                    UiLog.Write("app: throw-test throws");
                    throw new InvalidOperationException("throw-test");
                };
                throwTimer.Start();
            }
#endif
            Shell.HostSelfTest.Schedule(window, core, Environment.GetCommandLineArgs());
            UiLog.Write("app: window activated");
        }
        catch (Exception ex)
        {
            UiLog.Write($"app: launch failed {ex}");
            LaunchFailed(ex);
        }
    }

    /// <summary>
    /// The app could not start at all: the core library is missing or will
    /// not load (an install cut short, a file an antivirus took), or the
    /// window could not be built. Before, the process ended and the user
    /// saw nothing happen. Electron showed its own error box when its main
    /// process failed at startup; this is that box. In English, since the
    /// strings live in the core that did not load. A preview or a self-test
    /// run has nobody to read it and only ends.
    /// </summary>
    private void LaunchFailed(Exception ex)
    {
        var argv = Environment.GetCommandLineArgs();
        var unattended = PreviewQuery(argv) is not null
            || argv.Any(a => a.StartsWith("--host-selftest=", StringComparison.Ordinal));
        if (!unattended)
        {
            var reason = ex is DllNotFoundException or BadImageFormatException or EntryPointNotFoundException
                ? "A file it needs is missing or damaged."
                : ex.GetBaseException().Message;
            Shell.Win32.MessageBox(
                IntPtr.Zero,
                $"PangeaVPN could not start.\n\n{reason}\n\nInstalling it again from https://pangeavpn.org usually fixes this. " +
                "Your settings and account are kept.",
                "PangeaVPN",
                Shell.Win32.MB_OK | Shell.Win32.MB_ICONERROR | Shell.Win32.MB_SETFOREGROUND);
        }
        Environment.Exit(1);
    }

    /// <summary>
    /// app.getVersion(): the package version, prerelease and all ("0.8.3-rc.4").
    /// The assembly version cannot carry it: it is four numbers ("0.8.3.0"),
    /// which the update policy reads as a stable release equal to 0.8.3, so a
    /// candidate build asked the stable channel and was never offered its final.
    /// </summary>
    private static string AppVersion()
    {
        var informational = typeof(App).Assembly
            .GetCustomAttributes(typeof(System.Reflection.AssemblyInformationalVersionAttribute), false)
            .OfType<System.Reflection.AssemblyInformationalVersionAttribute>()
            .FirstOrDefault()?.InformationalVersion;
        // "+<commit>" is build metadata the SDK may append; it is not part of the version.
        var version = informational?.Split('+')[0].Trim();
        return string.IsNullOrEmpty(version) ? "0.0.0" : version;
    }

    private static string? PreviewQuery(string[] argv)
    {
        foreach (var flag in new[] { "--preview", "--ui-preview" })
        {
            if (argv.FirstOrDefault(a => a == flag || a.StartsWith(flag + "=", StringComparison.Ordinal)) is { } arg)
            {
                return arg.Length > flag.Length ? arg[(flag.Length + 1)..] : "";
            }
        }
        return null;
    }

    /// <summary>The window, in the theme, accent and language of the presenter's first tree.</summary>
    private void BuildWindow()
    {
        ThemeManager.Initialize(presenter!.Light, presenter.Accent);
        Strings.Load(core!, presenter.Lang);
        Vectors.Load(core!);
        Controls.DriftMapView.Load(core!);
        window = new MainWindow();
        // A thread's cursor is the hourglass until it sets one, and this one
        // never did: WinUI draws its cursors from pointer input, not from
        // WM_SETCURSOR. So a window shown under a pointer at rest (the tray
        // icon just clicked) had the hourglass until the pointer moved.
        Shell.Win32.SetCursor(Shell.Win32.LoadCursor(IntPtr.Zero, Shell.Win32.IDC_ARROW));
    }

    // requestSingleInstanceLock's lock: held for the life of the process.
    private static Mutex? instanceLock;

    /// <summary>
    /// The app: main.ts, ported into the core, runs from app.ready and
    /// drives the OS through the host. Its createWindow is when the window
    /// is built, in the language and theme of the presenter's first tree;
    /// main.ts shows it (or keeps it in the tray with --hidden).
    /// </summary>
    private void StartMain(string[] argv)
    {
#if DEBUG
        // --no-main-test: the main process never starts, to see the window
        // shown without it. Under a lock of its own, so it neither hands off
        // to a running app nor is handed to.
        var withoutMain = argv.Contains("--no-main-test");
        var lockName = withoutMain ? @"Local\PangeaVPN-desktop-no-main-test" : @"Local\PangeaVPN-desktop-instance";
#else
        const bool withoutMain = false;
        const string lockName = @"Local\PangeaVPN-desktop-instance";
#endif
        instanceLock = new Mutex(true, lockName, out var first);
        if (!first)
        {
            // Another instance holds the lock: it shows its window ("second-instance").
            for (var i = 0; i < 20 && !Shell.HostService.HandOff(argv); i++)
            {
                Thread.Sleep(100);
            }
            UiLog.Write("app: another instance is running; handed off");
            Exit();
            return;
        }
        // Closing the window is main.ts's to decide; the app lives in the tray.
        DispatcherShutdownMode = DispatcherShutdownMode.OnExplicitShutdown;
        var ui = Microsoft.UI.Dispatching.DispatcherQueue.GetForCurrentThread();
        host = new Shell.HostService(core!, ui);
        host.WindowRequested += () => OpenMainWindow(ui);
        core!.StartEvents();
        var execPath = Environment.ProcessPath ?? "";
        // app.isPackaged: false for a build run from source (Debug), as
        // `electron .` was; it picks the daemon a dev build talks to.
#if DEBUG
        const bool isPackaged = false;
#else
        const bool isPackaged = true;
#endif
        _ = Task.Run(async () =>
        {
            var started = false;
            try
            {
                if (withoutMain)
                {
                    throw new InvalidOperationException("--no-main-test");
                }
                var ready = await core.CallAsync("app.ready", new
                {
                    argv,
                    isPackaged,
                    execPath,
                    // os.release(): "10.0.26100".
                    osRelease = $"{Environment.OSVersion.Version.Major}.{Environment.OSVersion.Version.Minor}.{Environment.OSVersion.Version.Build}",
                });
                UiLog.Write($"app: app.ready {ready}");
                started = ready.ValueKind == System.Text.Json.JsonValueKind.Object
                    && ready.TryGetProperty("started", out var value)
                    && value.ValueKind == System.Text.Json.JsonValueKind.True;
            }
            catch (Exception ex)
            {
                UiLog.Write($"app: app.ready failed {ex.Message}");
            }
            if (!started)
            {
                ui.TryEnqueue(() => ShowWithoutMain(ui));
            }
        });
    }

    /// <summary>
    /// The main process did not start, so nothing will ask for a window or
    /// a tray icon: the app would sit there unseen, holding the instance
    /// lock, and every later launch would hand off to it and show nothing.
    /// As the macOS and Linux shells do, it shows the window itself; closing
    /// that window ends the app, since there is no tray to live in.
    /// </summary>
    private void ShowWithoutMain(Microsoft.UI.Dispatching.DispatcherQueue ui)
    {
        if (window is not null)
        {
            return;
        }
        UiLog.Write("app: the main process did not start; showing the window without it");
        try
        {
            OpenMainWindow(ui);
            // The host holds a close for main.ts to decide, and there is
            // no main.ts here to answer it.
            window!.AppWindow.Closing += (_, _) =>
            {
                UiLog.Write("app: the window was closed; ending");
                Exit();
            };
            window.Activate();
        }
        catch (Exception ex)
        {
            UiLog.Write($"app: no window either, ending: {ex}");
            Exit();
        }
    }

    private void OpenMainWindow(Microsoft.UI.Dispatching.DispatcherQueue ui)
    {
        if (window is not null)
        {
            return;
        }
        presenter = new Shell.PresenterShell(core!, ui, null, host);
        BuildWindow();
        presenter.LinkRequested += url => host?.RequestOpen(url);
        presenter.Attach(window!);
        host!.Attach(window!);
        UiLog.Write("app: window created");
    }
}

/// <summary>
/// Startup and crash lines, kept where a support report picks them up: the
/// core reads this file into a diagnostics report (desktopcore.ShellLogPath,
/// the user state folder's logs\ui.log).
/// </summary>
internal static class UiLog
{
    private static readonly object Gate = new();
    private const long MaxBytes = 1 << 20;
    private static readonly string PathName = System.IO.Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData), "pangeavpn-desktop", "logs", "ui.log");

    public static void Write(string line)
    {
        try
        {
            lock (Gate)
            {
                Directory.CreateDirectory(System.IO.Path.GetDirectoryName(PathName)!);
                // Kept within a megabyte: past it the log moves to ui.log.1
                // (replacing the one before) and starts again.
                var file = new FileInfo(PathName);
                if (file.Exists && file.Length > MaxBytes)
                {
                    File.Move(PathName, PathName + ".1", overwrite: true);
                }
                File.AppendAllText(PathName, $"{DateTime.UtcNow:O} {line}{Environment.NewLine}");
            }
        }
        catch
        {
            // Logging must never take the app down.
        }
    }
}
