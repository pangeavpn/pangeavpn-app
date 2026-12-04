using Microsoft.UI.Xaml;
using PangeaVPN.Core;

namespace PangeaVPN;

public partial class App : Application
{
    private MainWindow? window;
    private CoreClient? core;

    public App()
    {
        InitializeComponent();
    }

    protected override void OnLaunched(LaunchActivatedEventArgs args)
    {
        var version = typeof(App).Assembly.GetName().Version?.ToString() ?? "0.0.0";
        core = new CoreClient(version);
        window = new MainWindow(core);
        window.Closed += (_, _) => core.Dispose();
        window.Activate();
    }
}
