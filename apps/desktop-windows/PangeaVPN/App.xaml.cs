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
            var version = typeof(App).Assembly.GetName().Version?.ToString() ?? "0.0.0";
            UiLog.Write("app: loading core");
            core = new CoreClient(version);
            UiLog.Write("app: core loaded, opening window");
            var argv = Environment.GetCommandLineArgs();
            var preview = Preview.FromArgs(argv);
            // --ui-preview=<query>: the presenter on the Go mock bridge, the
            // same query the renderer's preview server takes.
            var uiPreview = argv.FirstOrDefault(a => a.StartsWith("--ui-preview=", StringComparison.Ordinal))?["--ui-preview=".Length..];
            if (uiPreview is null && preview.State is null && !argv.Any(a => a.StartsWith("--host-selftest=", StringComparison.Ordinal)))
            {
                StartMain(argv);
                return;
            }
            if (uiPreview is not null)
            {
                // The window is built in the language, theme and accent the
                // presenter's first tree has.
                presenter = new Shell.PresenterShell(core, Microsoft.UI.Dispatching.DispatcherQueue.GetForCurrentThread(), uiPreview);
                ThemeManager.Initialize(presenter.Light, presenter.Accent);
                Strings.Load(core, presenter.Lang);
            }
            else
            {
                ThemeManager.Initialize(preview.Light, preview.Accent);
                Strings.Load(core, preview.Locale);
            }
            Vectors.Load(core);
            Controls.DriftMapView.Load(core);
            window = new MainWindow(core, uiPreview is null ? preview.State : new MainViewState());
            window.Closed += (_, _) =>
            {
                presenter?.Dispose();
                host?.Dispose();
                core.Dispose();
            };
            presenter?.Attach(window);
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
        ThemeManager.Initialize(presenter.Light, presenter.Accent);
        Strings.Load(core!, presenter.Lang);
        Vectors.Load(core!);
        Controls.DriftMapView.Load(core!);
        window = new MainWindow(core!, new MainViewState());
        presenter.LinkRequested += url => host?.RequestOpen(url);
        presenter.Attach(window);
        host!.Attach(window);
        UiLog.Write("app: window created");
    }
}

/// <summary>Startup and crash lines, kept where a support report can pick them up.</summary>
internal static class UiLog
{
    private static readonly object Gate = new();
    private static readonly string PathName = System.IO.Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData), "pangeavpn-desktop", "logs", "ui.log");

    public static void Write(string line)
    {
        try
        {
            lock (Gate)
            {
                Directory.CreateDirectory(System.IO.Path.GetDirectoryName(PathName)!);
                File.AppendAllText(PathName, $"{DateTime.UtcNow:O} {line}{Environment.NewLine}");
            }
        }
        catch
        {
            // Logging must never take the app down.
        }
    }
}
