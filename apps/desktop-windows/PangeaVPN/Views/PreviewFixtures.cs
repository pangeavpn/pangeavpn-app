using System.Globalization;
using System.Text.RegularExpressions;
using PangeaVPN.Controls;
using PangeaVPN.Core;

namespace PangeaVPN.Views;

/// <summary>
/// The preview's data, as apps/desktop/scripts/preview/mock-bridge.js serves
/// it to the renderer, shaped the way index.ts shapes it (regions.ts's
/// grouping, buildRegionRow's captions, the device list's order). The Go
/// presenter replaces all of this with live data.
/// </summary>
internal static partial class PreviewFixtures
{
    public sealed record Server(string Id, string Name, string Country, int Load, bool Multihop = false);

    public static IReadOnlyList<Server> Servers(bool many)
    {
        var list = new List<Server>
        {
            new("us-east-1", "New Jersey", "US", 20, true),
            new("eu-west-1", "London", "GB", 35, true),
            new("eu-west-2", "Amsterdam", "NL", 10),
            new("eu-central-2", "Frankfurt", "DE", 55, true),
        };
        if (many)
        {
            list.AddRange(
            [
                new("us-west-1", "Los Angeles", "US", 42),
                new("us-west-2", "Los Angeles", "US", 81),
                new("ca-east-1", "Toronto", "CA", 18),
                new("fr-par-1", "Paris", "FR", 64),
                new("es-mad-1", "Madrid", "ES", 27),
                new("ch-zrh-1", "Zurich", "CH", 12, true),
                new("se-sto-1", "Stockholm", "SE", 33, true),
                new("pl-waw-1", "Warsaw", "PL", 93),
                new("jp-tyo-1", "Tokyo", "JP", 71),
                new("jp-tyo-2", "Tokyo", "JP", 48),
                new("sg-sin-1", "Singapore", "SG", 39),
                new("au-syd-1", "Sydney", "AU", 22),
                new("br-sao-1", "São Paulo", "BR", 58),
            ]);
        }
        return list;
    }

    /// <summary>The server the mock reports as last used.</summary>
    public const string LastServerId = "us-east-1";

    public sealed record Region(string Key, string Name, string Country, IReadOnlyList<Server> Nodes)
    {
        /// <summary>pickNode: the lightest node.</summary>
        public Server Best => Nodes.Aggregate((best, n) => n.Load < best.Load ? n : best);
    }

    [GeneratedRegex(@"-\d+$")]
    private static partial Regex Suffix();

    [GeneratedRegex(@"\s+\d+$")]
    private static partial Regex NameOrdinal();

    public static string RegionKeyOf(string id) => Suffix().Replace(id, "");

    /// <summary>regions.ts groupRegions: nodes grouped by id without its ordinal, in first-seen order.</summary>
    public static IReadOnlyList<Region> Group(IEnumerable<Server> servers) =>
        servers.GroupBy(s => RegionKeyOf(s.Id))
            .Select(g => new Region(g.Key, NameOrdinal().Replace(g.First().Name, ""), g.First().Country, g.ToList()))
            .ToList();

    /// <summary>buildLoadIndicator: clamped, rounded, and its level.</summary>
    public static LoadInfo Load(int load)
    {
        var pct = Math.Clamp(load, 0, 100);
        var level = pct > 90 ? "high" : pct > 75 ? "mid" : "low";
        return new LoadInfo(pct, level, Strings.T("serverPicker.loadPct", "pct", pct), Strings.T("serverPicker.load", "pct", pct));
    }

    private static string Count(int n) => n.ToString(CultureInfo.InvariantCulture);

    /// <summary>buildRegionRow's caption: the node, or "N servers · auto" / "node · best of N" when grouped.</summary>
    public static RegionRow Row(Region region, string currentId, string? entryBadge = null, bool disabled = false)
    {
        var node = region.Best;
        var current = region.Nodes.Any(n => n.Id == currentId);
        var count = region.Nodes.Count;
        var sub = current
            ? count > 1 ? Strings.T("region.bestOf", new Dictionary<string, object> { ["node"] = node.Id, ["count"] = Count(count) }) : node.Id
            : count > 1 ? Strings.T("region.autoOf", "count", Count(count)) : node.Id;
        return new RegionRow(region.Key, region.Country, region.Name, sub, current, disabled, Load(node.Load), entryBadge);
    }

    /// <summary>renderRegionPicker with no recent regions: one "All regions" (or "Exit regions") group.</summary>
    public static ServerPickerState Picker(bool many, bool multihop, string? expand = null)
    {
        var regions = Group(Servers(many));
        // Multihop with an automatic entry: the lightest entry-capable node outside the exit region.
        string? entryKey = null;
        if (multihop)
        {
            var exitKey = RegionKeyOf(LastServerId);
            entryKey = Servers(many).Where(s => s.Multihop && RegionKeyOf(s.Id) != exitKey)
                .OrderBy(s => s.Load).Select(s => RegionKeyOf(s.Id)).FirstOrDefault();
        }
        var rows = regions.Select(r =>
        {
            var badge = r.Key == entryKey ? Strings.T("multihop.entryBadge") : null;
            var nodes = r.Nodes.Count < 2
                ? (IReadOnlyList<PickerNode>)[]
                : r.Nodes.Select(n => new PickerNode(n.Id, n.Id == r.Best.Id ? Strings.T("region.badgeBest") : null, Load(n.Load))).ToList();
            return new PickerRegion(Row(r, LastServerId, badge), nodes, r.Key == expand);
        }).ToList();
        return new ServerPickerState([new PickerGroup(Strings.T(multihop ? "multihop.exitRegions" : "serverPicker.all"), rows)]);
    }

    /// <summary>The entry popover with Auto chosen: the exit's region disabled, the hint naming Auto's pick.</summary>
    public static (IReadOnlyList<EntryChip> Chips, string Hint) EntryChips(bool many)
    {
        var exitKey = RegionKeyOf(LastServerId);
        var regions = Group(Servers(many).Where(s => s.Multihop));
        var auto = regions.Where(r => r.Key != exitKey).OrderBy(r => r.Best.Load).FirstOrDefault();
        var chips = new List<EntryChip> { new("auto", null, Strings.T("multihop.auto"), true, false) };
        chips.AddRange(regions.Select(r => new EntryChip(r.Key, r.Country, r.Name, false, r.Key == exitKey,
            r.Key == exitKey ? Strings.T("multihop.sameAsExit") : null)));
        var hint = auto is null ? Strings.T("multihop.noEntries") : Strings.T("multihop.autoVia", "region", auto.Name);
        return (chips, hint);
    }

    /// <summary>?devices=n: Swift Fox (this device), Calm Owl, Iron Stag, … added a month apart.</summary>
    public static IReadOnlyList<DeviceRow> Devices(int count)
    {
        string[] names = ["Swift Fox", "Calm Owl", "Iron Stag", "Pale Wren", "Bold Hawk"];
        return names.Take(count).Select((name, i) =>
        {
            var added = new DateTime(2026, 9 - i, 10 + i, 12, 0, 0, DateTimeKind.Utc);
            return new DeviceRow($"dev-{i + 1}", name, Strings.T("devices.added", "date", FormatDate(added)), i == 0);
        }).ToList();
    }

    /// <summary>toLocaleDateString(locale, { year: "numeric", month: "short", day: "numeric" }).</summary>
    public static string FormatDate(DateTime date)
    {
        if (Strings.Locale.StartsWith("en", StringComparison.Ordinal))
        {
            return date.ToString("MMM d, yyyy", CultureInfo.InvariantCulture);
        }
        // Intl keeps the Gregorian calendar and Latin digits ("10 سبتمبر 2026");
        // .NET's ar culture would otherwise count in Umm al-Qura.
        var culture = (CultureInfo)CultureInfo.GetCultureInfo(Strings.Locale).Clone();
        culture.DateTimeFormat.Calendar = new GregorianCalendar();
        return date.ToString("d MMM yyyy", culture);
    }
}
