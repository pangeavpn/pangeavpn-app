using Microsoft.UI.Xaml;

namespace PangeaVPN.Views;

/// <summary>
/// The overlays' half of --preview: the renderer preview's query (mock-bridge.js
/// options such as servers=many, devices=3, sub=expired) plus open=… for what
/// a click opens there, each filled from <see cref="PreviewFixtures"/>.
///
///   open=picker | multihop | update | diagnostics | diagnosticsResult | devices | logs
///   toast=success | error      sub=expired | none      daemon=down | setup | loading
///   auth=0&amp;login=limit&amp;devices=3 (device limit)   auth=0&amp;login=browser (browser sign-in)
///   multihop=1 (the hero and picker in multihop mode)   expand=&lt;region key&gt; (open a region's nodes)
/// </summary>
internal static class OverlayPreview
{
    public static void Apply(FrameworkElement root)
    {
        var q = Preview.Current?.Query ?? new Dictionary<string, string>();
        string? Get(string key) => q.TryGetValue(key, out var v) ? v : null;
        T? Find<T>(string name) where T : class => root.FindName(name) as T;

        var many = Get("servers") == "many";
        var multihop = Get("multihop") == "1" || Get("open") == "multihop";

        if (Find<ServerPickerView>("ServerPicker") is { } picker)
        {
            picker.Render(PreviewFixtures.Picker(many, multihop, Get("expand")));
            if (Get("open") == "picker")
            {
                picker.Open(animate: false);
            }
        }

        // open=multihop: the entry popover under the tiles, as a click on the Entry tile opens it.
        if (Get("open") == "multihop" && Find<MultihopPopoverView>("MultihopPopover") is { } pop
            && Find<FrameworkElement>("HeroCard") is { } card && Find<FrameworkElement>("RegionSlots") is { } slots)
        {
            var (chips, hint) = PreviewFixtures.EntryChips(many);
            pop.Render(chips, hint);
            void Place(object? s, RoutedEventArgs? e)
            {
                root.Loaded -= Place;
                pop.Open(card, slots);
            }
            if (root.IsLoaded)
            {
                Place(null, null);
            }
            else
            {
                root.Loaded += Place;
            }
        }

        // update=available|progress: the mock announces 0.12.0 on load; macOS installs in place.
        if (Get("update") is { } update && Find<UpdateModalView>("UpdateView") is { } updateView)
        {
            var installs = (Get("platform") ?? "darwin") == "darwin";
            updateView.Show("0.0.0-preview", "0.12.0", installs ? "update.install" : "update.download");
            if (update == "progress")
            {
                updateView.SetMessage(Core.Strings.T("update.downloadingPercent", "percent", 42));
            }
        }

        if (Get("open") is "diagnostics" or "diagnosticsResult" && Find<DiagnosticsModalView>("DiagnosticsView") is { } diag)
        {
            diag.Show();
            if (Get("open") == "diagnosticsResult")
            {
                // window.sendDiagnostics in the mock: { ok: true, reportCode: "PREV-IEW0" }.
                diag.ShowResult(true, "PREV-IEW0");
            }
        }

        // daemon=down: the loading screen with the mock's refusal; with open=recovery, the
        // recovery screen it gives way to after 30s. daemon=setup: the account-setup variant.
        var daemon = Get("daemon");
        if (daemon == "down" && Get("open") != "recovery" && Find<LoadingView>("LoadingView") is { } loading)
        {
            loading.Show("daemon unavailable");
        }
        if ((daemon == "setup" || (daemon == "down" && Get("open") == "recovery"))
            && Find<DaemonRecoveryView>("DaemonRecoveryView") is { } recovery)
        {
            recovery.Show(daemon == "down" ? "daemon unavailable" : "");
            recovery.SetAccountSetup(daemon == "setup");
            if (Get("working") == "1")
            {
                recovery.SetWorking(true);
            }
        }

        // toast=success: Check for Updates when current; toast=error: five clicks on the version.
        if (Get("toast") is { } toast && Find<Controls.ToastHost>("ToastContainer") is { } toasts)
        {
            toasts.Show(Core.Strings.T(toast == "success" ? "update.onLatest" : "verbose.on"),
                toast == "success" ? 4000 : 5000, toast == "success");
        }

        if (Get("open") == "devices" && Find<DevicesModalView>("DevicesView") is { } devices)
        {
            devices.ShowLoading();
            devices.Render(PreviewFixtures.Devices(int.TryParse(Get("devices"), out var n) ? n : 0));
        }
    }
}
