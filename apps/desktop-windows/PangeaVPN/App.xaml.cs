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
        UnhandledException += (_, e) => UiLog.Write($"app: unhandled {e.Exception}");
        AppDomain.CurrentDomain.UnhandledException += (_, e) => UiLog.Write($"app: domain unhandled {e.ExceptionObject}");
        InitializeComponent();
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
            Shell.HostSelfTest.Schedule(window, core, Environment.GetCommandLineArgs());
            UiLog.Write("app: window activated");
        }
        catch (Exception ex)
        {
            UiLog.Write($"app: launch failed {ex}");
            throw;
        }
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
        instanceLock = new Mutex(true, @"Local\PangeaVPN-desktop-instance", out var first);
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
            try
            {
                var ready = await core.CallAsync("app.ready", new
                {
                    argv,
                    isPackaged,
                    execPath,
                    // os.release(): "10.0.26100".
                    osRelease = $"{Environment.OSVersion.Version.Major}.{Environment.OSVersion.Version.Minor}.{Environment.OSVersion.Version.Build}",
                });
                UiLog.Write($"app: app.ready {ready}");
            }
            catch (Exception ex)
            {
                UiLog.Write($"app: app.ready failed {ex.Message}");
            }
        });
    }

    private void OpenMainWindow(Microsoft.UI.Dispatching.DispatcherQueue ui)
    {
        if (window is not null)
        {
            return;
        }
        presenter = new Shell.PresenterShell(core!, ui, null);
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
