using PangeaVPN.Controls;

namespace PangeaVPN;

/// <summary>
/// --preview=state=connected&amp;theme=light&amp;accent=ocean&amp;lang=fr renders a
/// fixed screen with no daemon, matching what the renderer's preview server
/// (apps/desktop/scripts/preview, mock-bridge.js) shows for the same query,
/// so the two can be screenshotted side by side.
/// </summary>
internal sealed record Preview(MainViewState? State, bool Light, string? Accent, string? Locale)
{
    /// <summary>The query, for views that set themselves up from it (open=settings|menu, section=, pane=).</summary>
    public IReadOnlyDictionary<string, string> Query { get; init; } = new Dictionary<string, string>();

    /// <summary>The running preview, or null outside --preview.</summary>
    public static Preview? Current { get; private set; }

    public static Preview FromArgs(string[] args)
    {
        var arg = args.FirstOrDefault(a => a.StartsWith("--preview", StringComparison.Ordinal));
        if (arg is null)
        {
            return new Preview(null, false, null, null);
        }
        var query = arg.Contains('=') ? arg[(arg.IndexOf('=') + 1)..] : "";
        var q = query.Split('&', StringSplitOptions.RemoveEmptyEntries)
            .Select(kv => kv.Split('=', 2))
            .ToDictionary(kv => kv[0], kv => kv.Length > 1 ? Uri.UnescapeDataString(kv[1]) : "");
        var state = (q.GetValueOrDefault("state") ?? "disconnected").ToUpperInvariant();
        // auth=0 (mock-bridge.js) signs out, so the login screen covers the shell.
        var login = q.GetValueOrDefault("auth") == "0" || state == "LOGIN";
        if (login)
        {
            state = "DISCONNECTED";
        }
        var live = state is "CONNECTED";
        // mock-bridge.js: New Jersey (us-east-1, 20%) is the last server; the
        // London tile is the eu-west group; one region is left for the picker.
        var regions = new List<RegionRow>
        {
            new("us-east", "US", "New Jersey", "us-east-1", true, false, new LoadInfo(20, "low", "20%", "Load 20%"), null),
            new("eu-west", "GB", "London", "2 servers · auto", false, false, new LoadInfo(10, "low", "10%", "Load 10%"), null),
        };
        return Current = new Preview(new MainViewState
        {
            State = state,
            PostQuantum = live,
            Session = live ? "00:04" : "—",
            Down = live ? "117.7 MB" : "—",
            Up = live ? "22.4 MB" : "—",
            Via = live ? "Stealth" : "—",
            Regions = regions,
            MoreCount = "1 more",
            // canRotate(): connected, with another server left to try.
            CanRotate = live,
            Version = "0.0.0-preview",
            ShowLogin = login,
            ShowConnect = state is not ("CONNECTED" or "CONNECTING"),
            Message = live ? "Connected." : "",
        }, q.GetValueOrDefault("theme") == "light", q.GetValueOrDefault("accent"), q.GetValueOrDefault("lang")) { Query = q };
    }
}
