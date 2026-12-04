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
        var q = Preview.Query;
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
    }
}
