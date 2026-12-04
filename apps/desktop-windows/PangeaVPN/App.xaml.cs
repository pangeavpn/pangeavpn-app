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
            if (presenter is not null)
            {
                presenter.Attach(window);
            }
            else if (preview.State is null)
            {
                // The OS surface main.ts drove through Electron (tray, hotkeys,
                // notifications, window placement), now driven by the core.
                host = new Shell.HostService(core, window);
            }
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
