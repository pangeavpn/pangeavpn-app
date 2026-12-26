using Microsoft.UI;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Media;
using Windows.UI;

namespace PangeaVPN.Theme;

/// <summary>
/// The renderer's theme and accent: body[data-theme] becomes RequestedTheme
/// on each registered root, and the accent family (styles.css derives every
/// accent shade from --accent-rgb) is a set of shared brushes recoloured in
/// place, so everything bound to them follows.
/// </summary>
public static class ThemeManager
{
    // accentThemes.ts: the single source of truth for the accent.
    public static readonly IReadOnlyDictionary<string, (Color Rgb, Color Hover)> AccentThemes =
        new Dictionary<string, (Color, Color)>
        {
            ["terra"] = (Rgb(195, 86, 43), Hex(0xa84a25)),
            ["purple"] = (Rgb(132, 81, 201), Hex(0x6f41b0)),
            ["ocean"] = (Rgb(43, 123, 195), Hex(0x226499)),
            ["emerald"] = (Rgb(38, 128, 79), Hex(0x1d6a40)),
            ["rose"] = (Rgb(195, 43, 94), Hex(0xa32450)),
        };

    public const string DefaultAccent = "terra";

    private static readonly List<WeakReference<FrameworkElement>> Roots = [];

    public static string Accent { get; private set; } = DefaultAccent;

    public static bool IsLight { get; private set; }

    public static event Action? Changed;

    private static ResourceDictionary Res => Application.Current.Resources;

    /// <summary>Applies the stored theme and accent; call once after App.xaml loads.</summary>
    public static void Initialize(bool light, string? accent)
    {
        IsLight = light;
        Accent = accent is not null && AccentThemes.ContainsKey(accent) ? accent : DefaultAccent;
        Apply();
    }

    public static void Register(FrameworkElement root)
    {
        Roots.Add(new WeakReference<FrameworkElement>(root));
        root.RequestedTheme = IsLight ? ElementTheme.Light : ElementTheme.Dark;
    }

    public static void SetTheme(bool light)
    {
        IsLight = light;
        foreach (var root in Roots.Select(weak => weak.TryGetTarget(out var r) ? r : null).OfType<FrameworkElement>())
        {
            root.RequestedTheme = light ? ElementTheme.Light : ElementTheme.Dark;
        }
        Apply();
    }

    public static void SetAccent(string? name)
    {
        Accent = name is not null && AccentThemes.ContainsKey(name) ? name : DefaultAccent;
        Apply();
    }

    public static Color AccentColor => AccentThemes[Accent].Rgb;

    private static void Apply()
    {
        var (rgb, hover) = AccentThemes[Accent];
        Set("Accent", rgb);
        Set("AccentHover", hover);
        // --accent-glow: rgb(var(--accent-rgb) / 0.15), softened to 0.10 on cream.
        Set("AccentGlow", WithAlpha(rgb, IsLight ? 0.10 : 0.15));
        Set("AccentSelection", WithAlpha(rgb, 0.4));
        Set("AccentText", Hex(0xfbf9f2));
        // The current tile's linear-gradient(160deg, rgb(var(--accent-rgb) / 0.22), ...).
        Set("AccentTileTint", WithAlpha(rgb, 0.22));
        // The login aside's radial glow, rgb(var(--accent-rgb) / 0.22).
        Set("AccentGlowStrong", WithAlpha(rgb, 0.35));
        Changed?.Invoke();
    }

    // The brushes are declared in Tokens.xaml; recolouring them in place keeps
    // every StaticResource reference live.
    private static void Set(string key, Color color) => ((SolidColorBrush)Res[key]).Color = color;

    public static Color WithAlpha(Color c, double alpha) =>
        Color.FromArgb((byte)Math.Round(alpha * 255), c.R, c.G, c.B);

    private static Color Rgb(byte r, byte g, byte b) => Color.FromArgb(255, r, g, b);

    private static Color Hex(uint rgb) => Color.FromArgb(255, (byte)(rgb >> 16), (byte)(rgb >> 8), (byte)rgb);

    /// <summary>A theme brush by token name, resolved for the current theme.</summary>
    public static Color Token(string key)
    {
        var theme = IsLight ? "Light" : "Dark";
        var dict = Res.MergedDictionaries
            .Where(d => d.ThemeDictionaries.ContainsKey(theme))
            .Select(d => (ResourceDictionary)d.ThemeDictionaries[theme])
            .First(d => d.ContainsKey("BgBase"));
        return dict[key] switch
        {
            SolidColorBrush b => b.Color,
            Color c => c,
            _ => Colors.Transparent,
        };
    }
}
