using System.Globalization;
using System.Text.Json;
using System.Text.RegularExpressions;

namespace PangeaVPN.Core;

/// <summary>
/// The renderer's t() and the main process's mt(), over the catalogues the
/// core serves (i18n.catalog). Plain keys resolve here; a value with plural
/// forms goes through the core's i18n.t so the CLDR rules live in one place.
/// </summary>
internal static partial class Strings
{
    private static CoreClient? core;
    private static Dictionary<string, string> messages = [];
    private static Dictionary<string, string> main = [];

    public static string Locale { get; private set; } = "en";

    public static bool IsRtl { get; private set; }

    public static void Load(CoreClient c, string? stored)
    {
        core = c;
        var cat = c.Call("i18n.catalog", new { stored = stored ?? "system", os = CultureInfo.CurrentUICulture.Name });
        Locale = cat.GetProperty("locale").GetString() ?? "en";
        IsRtl = cat.GetProperty("dir").GetString() == "rtl";
        messages = cat.GetProperty("messages").Deserialize<Dictionary<string, string>>() ?? [];
        main = cat.GetProperty("main").Deserialize<Dictionary<string, string>>() ?? [];
    }

    [GeneratedRegex(@"\{(\w+)\}")]
    private static partial Regex Placeholder();

    /// <summary>t(key, params).</summary>
    public static string T(string key, IReadOnlyDictionary<string, object>? args = null)
    {
        if (!messages.TryGetValue(key, out var raw))
        {
            return key;
        }
        if (raw.StartsWith("@plural:", StringComparison.Ordinal) && core is not null)
        {
            return core.Call("i18n.t", new { locale = Locale, key, @params = args }).GetString() ?? key;
        }
        return Interpolate(raw, args);
    }

    public static string T(string key, string name, object value) =>
        T(key, new Dictionary<string, object> { [name] = value });

    /// <summary>mt(key, params): tray, notifications, dialogs.</summary>
    public static string MT(string key, IReadOnlyDictionary<string, object>? args = null) =>
        Interpolate(main.GetValueOrDefault(key) ?? key, args);

    private static string Interpolate(string template, IReadOnlyDictionary<string, object>? args) =>
        args is null ? template : Placeholder().Replace(template, m =>
            args.TryGetValue(m.Groups[1].Value, out var v) ? Convert.ToString(v, CultureInfo.InvariantCulture) ?? "" : m.Value);

    /// <summary>i18n LOCALES: each language's code and its own name, for the language picker.</summary>
    public static IReadOnlyList<(string Code, string NativeName)> Locales()
    {
        if (core is null)
        {
            return [];
        }
        return core.Call("i18n.locales").EnumerateArray()
            .Select(l => (l.GetProperty("code").GetString() ?? "", l.GetProperty("nativeName").GetString() ?? ""))
            .ToList();
    }

    /// <summary>The renderer's text-transform: uppercase, in the active locale.</summary>
    public static string Upper(string s) => s.ToUpper(CultureInfo.GetCultureInfo(Locale));
}
