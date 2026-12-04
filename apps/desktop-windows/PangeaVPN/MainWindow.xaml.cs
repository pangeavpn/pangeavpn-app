using System.Text.Json;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using PangeaVPN.Core;
using Windows.Graphics;

namespace PangeaVPN;

public sealed partial class MainWindow : Window
{
    private readonly CoreClient core;
    private string daemonState = "DISCONNECTED";
    private bool daemonReachable = true;

    public MainWindow(CoreClient core)
    {
        this.core = core;
        InitializeComponent();
        AppWindow.Resize(new SizeInt32(380, 640));
        Render();

        core.EventReceived += OnCoreEvent;
        core.StartEvents();
        _ = core.CallAsync("status.watch", new { intervalMs = 1000 });
    }

    // Raised on the core's event thread.
    private void OnCoreEvent(CoreEvent ev)
    {
        DispatcherQueue.TryEnqueue(() =>
        {
            switch (ev.Type)
            {
                case "daemon":
                    daemonReachable = ev.Data.GetProperty("reachable").GetBoolean();
                    break;
                case "status":
                    daemonState = ev.Data.GetProperty("state").GetString() ?? "DISCONNECTED";
                    DetailText.Text = Describe(ev.Data);
                    break;
            }
            Render();
        });
    }

    private void Render()
    {
        // TODO(i18n): strings come from the shared translation table once the
        // resw generator exists (see docs/native-desktop.md).
        StateText.Text = !daemonReachable ? "Service not running" : daemonState switch
        {
            "CONNECTED" => "Connected",
            "CONNECTING" => "Connecting…",
            "DISCONNECTING" => "Disconnecting…",
            "ERROR" => "Connection problem",
            _ => "Disconnected",
        };
        ConnectButton.IsEnabled = daemonReachable && daemonState != "DISCONNECTING";
        ConnectButton.Content = IsActive ? "Disconnect" : "Connect";
    }

    private bool IsActive => daemonState is "CONNECTED" or "CONNECTING" or "ERROR";

    private static string Describe(JsonElement status)
    {
        var transport = status.TryGetProperty("activeTransport", out var t) ? t.GetString() : null;
        if (string.IsNullOrEmpty(transport) && status.TryGetProperty("connectingTransport", out var c))
        {
            transport = c.GetString();
        }
        return string.IsNullOrEmpty(transport) ? "" : $"via {transport}";
    }

    private async void OnConnectClick(object sender, RoutedEventArgs e)
    {
        ConnectButton.IsEnabled = false;
        try
        {
            if (IsActive)
            {
                await core.CallAsync("daemon.disconnect", new { reason = "user" });
                return;
            }
            // session.prepare signs in to the hub and stores a profile with the
            // daemon; until it is ported out of daemon/mobile it answers not_ported.
            var prepared = await core.CallAsync("session.prepare");
            var profileId = prepared.GetProperty("profileId").GetString();
            await core.CallAsync("daemon.connect", new { profileId });
        }
        catch (CoreException ex)
        {
            Notice.Severity = InfoBarSeverity.Warning;
            Notice.Title = ex.Code;
            Notice.Message = ex.Message;
            Notice.IsOpen = true;
        }
        finally
        {
            Render();
        }
    }
}
