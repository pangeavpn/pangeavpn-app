using System.Globalization;
using PangeaVPN.Controls;
using PangeaVPN.Core;

namespace PangeaVPN.Views;

/// <summary>
/// The main screen's state read off the presenter's tree: every field is one
/// element of index.html as index.ts left it, so the native view shows what
/// the renderer would, with no rules of its own.
/// </summary>
internal static class MainFromDom
{
    public static MainViewState Build(UiDocument d)
    {
        string Text(string id) => d[id]?.TextContent ?? "";
        bool Shown(string id) => d[id] is { } n && !n.Hidden;

        var body = d.Body;
        var connect = d["serverConnectBtn"];
        var rotate = d["serverRotateBtn"];
        var multihop = d["multihopBtn"];
        var disconnect = d["serverDisconnectBtn"];
        return new MainViewState
        {
            State = body?.Attr("data-state") ?? "DISCONNECTED",
            Offline = body?.Attr("data-offline") == "true",
            StateLabel = Text("state"),
            Headline = d["heroHeadline"]?.Children
                .Select(n => (n.IsText ? n.Text ?? "" : n.TextContent, n.Tag == "strong"))
                .Where(r => r.Item1.Length > 0)
                .ToList() ?? [],
            FactKeys = d["factSession"]?.Parent?.Parent?.Elements
                .Select(f => f.FindClass("fact-key")?.TextContent ?? "")
                .ToList() ?? [],
            PqLabel = d["heroPq"]?.FindClass("hero-pq-label")?.TextContent ?? "",
            PqTitle = d["heroPq"]?.Attr("title") ?? "",
            SplitLabel = d["heroSplit"]?.FindClass("hero-split-label")?.TextContent ?? "",
            SplitTitle = d["heroSplit"]?.Attr("title") ?? "",
            InspectLabel = d["heroInspect"]?.FindClass("hero-split-label")?.TextContent ?? "",
            InspectTitle = d["heroInspect"]?.Attr("title") ?? "",
            TailscaleDnsLabel = d["heroTailscaleDns"]?.FindClass("hero-split-label")?.TextContent ?? "",
            TailscaleDnsTitle = d["heroTailscaleDns"]?.Attr("title") ?? "",
            ServerLabel = Text("heroServerLabel"),
            PickerLabel = Text("serverPickerLabel"),
            MultihopLabel = multihop?.Elements.FirstOrDefault(n => n.Tag == "span")?.TextContent ?? "",
            ConnectLabel = connect?.TextContent.Trim() ?? "",
            DisconnectLabel = disconnect?.TextContent.Trim() ?? "",
            ThemeTitle = d["themeToggleBtn"]?.Attr("title") ?? "",
            MenuTitle = d["menuBtn"]?.Attr("title") ?? "",
            MultihopTitle = multihop?.Attr("title") ?? "",
            RotateTitle = rotate?.Attr("title") ?? "",
            PostQuantum = Shown("heroPq"),
            Split = Shown("heroSplit"),
            Inspected = Shown("heroInspect"),
            TailscaleDns = Shown("heroTailscaleDns"),
            Detail = Text("detail"),
            Session = Text("factSession"),
            Down = Text("rxBytes"),
            Up = Text("txBytes"),
            Via = Text("factVia"),
            Regions = Regions(d["regionSlots"]),
            MultihopSlots = d["regionSlots"]?.Has("is-multihop") == true,
            MoreCount = Text("regionMoreCount"),
            RegionLayout = RegionLayouts.Parse(d.Root?.Attr("data-region-style")),
            CurrentLabel = RegionLayouts.CssString(d.Root?.Css("--region-current-label")),
            MultihopVisible = multihop is { Hidden: false },
            MultihopOn = multihop?.Attr("aria-pressed") == "true",
            CanRotate = rotate is { Hidden: false, Disabled: false },
            ShowConnect = connect is { Hidden: false },
            ConnectEnabled = connect is { Disabled: false },
            Message = Text("uiMessage"),
            Version = Text("appVersion"),
            ShowLogin = Shown("loginScreen"),
        };
    }

    private static IReadOnlyList<RegionRow> Regions(UiNode? slots)
    {
        if (slots is null)
        {
            return [];
        }
        var rows = new List<RegionRow>();
        // .region-slots.is-multihop .server-picker-overlay-item-load { display: none }
        var multihop = slots.Has("is-multihop");
        foreach (var row in slots.Elements.Where(n => n.Has("region-row")))
        {
            rows.Add(new RegionRow(
                row.Attr("data-key") ?? row.Key,
                "",
                row.FindClass("region-name")?.TextContent ?? "",
                row.FindClass("region-sub")?.TextContent ?? "",
                row.Attr("aria-current") == "true",
                row.Disabled,
                multihop ? null : Load(row.FindClass("server-picker-overlay-item-load")),
                row.FindClass("region-entry-badge")?.TextContent)
            {
                FlagSvg = row.FindClass("region-flag")?.SvgMarkup,
                Role = row.FindClass("region-role") is { Hidden: false } role ? role.TextContent : null,
                EntrySlot = row.Has("region-entry-slot"),
                Missing = row.Has("is-missing"),
            });
        }
        return rows;
    }

    // buildLoadIndicator: div.load-{level}[title] > span.load-bar > span.load-fill[width], span.load-pct.
    internal static LoadInfo? Load(UiNode? el)
    {
        if (el is null)
        {
            return null;
        }
        var level = el.Classes.FirstOrDefault(c => c.StartsWith("load-", StringComparison.Ordinal))?["load-".Length..] ?? "low";
        var width = el.FindClass("load-fill")?.Css("width") ?? "0%";
        _ = int.TryParse(width.TrimEnd('%'), NumberStyles.Integer, CultureInfo.InvariantCulture, out var pct);
        return new LoadInfo(pct, level, el.FindClass("load-pct")?.TextContent ?? "", el.Attr("title") ?? "");
    }
}
