using PangeaVPN.Controls;
using PangeaVPN.Core;

namespace PangeaVPN.Views;

/// <summary>
/// The region picker read off #serverPickerOverlayList as renderRegionPicker
/// left it: p.region-group-heading and div.region-group pairs, each row a
/// button.region-row or, for a region of several nodes, a div.region-wrap
/// with its .region-expand and .region-nodes. Every row and node carries its
/// element's key so a click goes back to that element.
/// </summary>
internal static class PickerFromDom
{
    public static ServerPickerState Build(UiDocument d)
    {
        var state = Groups(d);
        // applyRegionStyle: html[data-region-style] and the ledger's column titles on html's style.
        var html = d.Root;
        return state with
        {
            Layout = RegionLayouts.Parse(html?.Attr("data-region-style")),
            ColumnLocation = RegionLayouts.CssString(html?.Css("--region-column-location")),
            ColumnLoad = RegionLayouts.CssString(html?.Css("--region-column-load")),
        };
    }

    private static ServerPickerState Groups(UiDocument d)
    {
        var list = d["serverPickerOverlayList"];
        if (list is null)
        {
            return new ServerPickerState([]);
        }
        if (list.FindClass("server-picker-overlay-empty") is { } empty)
        {
            return new ServerPickerState([], empty.TextContent);
        }
        var groups = new List<PickerGroup>();
        string? heading = null;
        foreach (var el in list.Elements)
        {
            if (el.Has("region-group-heading"))
            {
                heading = el.TextContent;
            }
            else if (el.Has("region-group"))
            {
                groups.Add(new PickerGroup(heading ?? "", el.Elements.Select(Region).OfType<PickerRegion>().ToList()));
                heading = null;
            }
        }
        return new ServerPickerState(groups);
    }

    private static PickerRegion? Region(UiNode el)
    {
        if (el.Has("region-row"))
        {
            return new PickerRegion(Row(el), []);
        }
        if (!el.Has("region-wrap") || el.FindClass("region-row") is not { } row)
        {
            return null;
        }
        var nodes = el.FindClass("region-nodes");
        return new PickerRegion(
            Row(row),
            nodes?.Elements.Where(n => n.Has("region-node")).Select(n => new PickerNode(
                n.FindClass("region-node-id")?.TextContent ?? "",
                n.FindClass("region-node-badge")?.TextContent,
                MainFromDom.Load(n.FindClass("server-picker-overlay-item-load")))
            {
                DomKey = n.Key,
                A11y = Aria.Of(n),
            }).ToList() ?? [],
            nodes is { Hidden: false })
        {
            ExpandKey = el.FindClass("region-expand")?.Key,
            // The disclosure turns in place: its state is left to Expanded.
            ExpandA11y = Aria.Of(el.FindClass("region-expand")) with { Expanded = AriaTri.Unset },
        };
    }

    // buildRegionRow: flag, name over caption, the load, the entry badge.
    private static RegionRow Row(UiNode row) =>
        new(
            row.Attr("data-key") ?? row.Key,
            "",
            row.FindClass("region-name")?.TextContent ?? "",
            row.FindClass("region-sub")?.TextContent ?? "",
            row.Attr("aria-current") == "true",
            row.Disabled,
            MainFromDom.Load(row.FindClass("server-picker-overlay-item-load")),
            row.FindClass("region-entry-badge")?.TextContent)
        {
            FlagSvg = row.FindClass("region-flag")?.SvgMarkup,
            DomKey = row.Key,
            A11y = Aria.Of(row),
        };

    /// <summary>Whether each expandable region's nodes are shown, by its expand button's key.</summary>
    public static IReadOnlyDictionary<string, bool> Expanded(ServerPickerState state) =>
        state.Groups.SelectMany(g => g.Regions)
            .Where(r => r.ExpandKey is not null)
            .GroupBy(r => r.ExpandKey!)
            .ToDictionary(g => g.Key, g => g.First().Expanded);

    /// <summary>
    /// What a re-render must rebuild for: everything but whether a region is
    /// expanded, which turns its chevron in place.
    /// </summary>
    public static string Signature(ServerPickerState state)
    {
        var sb = new System.Text.StringBuilder(state.Empty ?? "");
        sb.Append('\u0004').Append(state.Layout).Append(state.ColumnLocation).Append('\u0004').Append(state.ColumnLoad);
        foreach (var g in state.Groups)
        {
            sb.Append('\u0001').Append(g.Heading);
            foreach (var r in g.Regions)
            {
                sb.Append('\u0002').Append(r.Row).Append(r.ExpandKey).Append(r.ExpandA11y);
                foreach (var n in r.Nodes)
                {
                    sb.Append('\u0003').Append(n);
                }
            }
        }
        return sb.ToString();
    }
}
