using System.Text.Json;

namespace PangeaVPN.Core;

/// <summary>
/// The renderer's icons and flags (view.vectors), fetched from the core once.
/// </summary>
internal static class Vectors
{
    private static Dictionary<string, string> icons = [];
    private static Dictionary<string, string> flags = [];
    private static string globe = "";

    public static string FlagViewBox { get; private set; } = "0 0 30 21";

    public static void Load(CoreClient core)
    {
        var doc = core.Call("view.vectors");
        icons = doc.GetProperty("icons").Deserialize<Dictionary<string, string>>() ?? [];
        var f = doc.GetProperty("flags");
        flags = f.GetProperty("marks").Deserialize<Dictionary<string, string>>() ?? [];
        globe = f.GetProperty("globe").GetString() ?? "";
        FlagViewBox = f.GetProperty("viewBox").GetString() ?? FlagViewBox;
    }

    public static string? Icon(string name) => icons.GetValueOrDefault(name);

    /// <summary>flags.ts buildFlag: the country's mark, or the globe when it has none.</summary>
    public static string FlagMarkup(string country) =>
        flags.GetValueOrDefault(country.Trim().ToUpperInvariant()) ?? globe;

    public static bool HasFlag(string country) => flags.ContainsKey(country.Trim().ToUpperInvariant());
}
