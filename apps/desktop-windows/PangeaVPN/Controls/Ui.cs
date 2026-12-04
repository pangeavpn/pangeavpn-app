using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using PangeaVPN.Core;
using PangeaVPN.Theme;

namespace PangeaVPN.Controls;

/// <summary>
/// Small builders for views assembled in code, with the CSS's numbers:
/// fonts as Chromium resolves them, line boxes pinned to Chromium's
/// line-height, theme tokens that follow a theme switch, and the physical
/// (non-mirroring) sides CSS margin-left/padding-right keep under RTL.
/// </summary>
internal static class Ui
{
    public static FontFamily Body => (FontFamily)Application.Current.Resources["BodyFont"];
    public static FontFamily Display => (FontFamily)Application.Current.Resources["DisplayFont"];
    public static FontFamily Mono => (FontFamily)Application.Current.Resources["MonoFont"];

    /// <summary>A one-line text block whose line box is pinned to the renderer's height.</summary>
    public static TextBlock Text(string text, double size, double lineHeight, string token, FontFamily? font = null,
        Windows.UI.Text.FontWeight? weight = null, object? tag = null)
    {
        var tb = new TextBlock
        {
            Text = text,
            FontFamily = font ?? Body,
            FontSize = size,
            LineHeight = lineHeight,
            LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
            TextWrapping = TextWrapping.NoWrap,
            Tag = tag,
        };
        if (weight is { } w)
        {
            tb.FontWeight = w;
        }
        return tb.WithThemeForeground(token);
    }

    /// <summary>CSS physical sides: margin-left stays on the left under dir=rtl, XAML would mirror it.</summary>
    public static Thickness Phys(double left, double top, double right, double bottom) =>
        Strings.IsRtl ? new Thickness(right, top, left, bottom) : new Thickness(left, top, right, bottom);

    public static Thickness Phys(Thickness t) => Phys(t.Left, t.Top, t.Right, t.Bottom);

    /// <summary>A theme token as a brush that follows the element's theme.</summary>
    public static T ThemeBrush<T>(this T el, DependencyProperty property, string token) where T : FrameworkElement
    {
        el.SetValue(property, new SolidColorBrush(ThemeManager.Token(token)));
        el.ActualThemeChanged += (_, _) => el.SetValue(property, new SolidColorBrush(ThemeManager.Token(token)));
        return el;
    }

    public static Brush Accent => (Brush)Application.Current.Resources["Accent"];

    private static string Lang => Strings.Locale.Split('-')[0];

    /// <summary>The locale's script is cursive (Arabic, Persian): Chromium draws it without letter-spacing.</summary>
    public static bool Cursive => Lang is "ar" or "fa";

    /// <summary>Takes the letter-spacing (and the trailing space it adds) off text in a cursive locale.</summary>
    public static void Untrack(params TextBlock[] blocks)
    {
        if (!Cursive)
        {
            return;
        }
        foreach (var tb in blocks)
        {
            tb.CharacterSpacing = 0;
            tb.Margin = new Thickness(tb.Margin.Left, tb.Margin.Top, 0, tb.Margin.Bottom);
        }
    }

    /// <summary>CSS's ch: the advance of "0" in the text block's own font.</summary>
    public static double Ch(TextBlock like)
    {
        var zero = new TextBlock
        {
            Text = "0",
            FontFamily = like.FontFamily,
            FontSize = like.FontSize,
            FontWeight = like.FontWeight,
            UseLayoutRounding = false,
        };
        zero.Measure(new Windows.Foundation.Size(double.PositiveInfinity, double.PositiveInfinity));
        return zero.DesiredSize.Width;
    }

    /// <summary>
    /// CSS's generic monospace (the fallback of "SF Mono","Fira Code",monospace
    /// and ui-monospace stacks) as Chromium on Windows picks it from the
    /// document's language: Consolas for en/es/fr, NSimSun for zh, Courier New
    /// for the rest (ar, fa, ru, uk). Switches a Consolas text block to that
    /// face and its normal line height (ascent and descent each rounded).
    /// </summary>
    public static TextBlock GenericMono(this TextBlock tb)
    {
        var (face, ascent, descent) = Lang switch
        {
            "en" or "es" or "fr" => ("Consolas", 0.0, 0.0),
            "zh" => ("NSimSun", 0.859, 0.141),
            _ => ("Courier New", 0.8325, 0.3003),
        };
        if (face != "Consolas")
        {
            tb.FontFamily = new FontFamily(face);
            tb.LineHeight = Math.Round(ascent * tb.FontSize) + Math.Round(descent * tb.FontSize);
        }
        return tb;
    }

    /// <summary>
    /// The display stack ("Sora","Space Grotesk",sans-serif) is Arial, which
    /// Chromium does not use for Arabic script: ar and fa titles come from
    /// Segoe UI, whose taller ascent sets the line box (when the line height
    /// is CSS's normal), and whose 600 is its Semibold face where Arial's is Bold.
    /// </summary>
    public static TextBlock DisplayScript(this TextBlock tb, int cssWeight = 700, bool normalLine = true)
    {
        if (Lang is "ar" or "fa")
        {
            tb.FontFamily = new FontFamily("Segoe UI");
            tb.FontWeight = cssWeight >= 700 ? Microsoft.UI.Text.FontWeights.Bold : Microsoft.UI.Text.FontWeights.SemiBold;
            if (normalLine)
            {
                tb.LineHeight = Math.Round(1.0791 * tb.FontSize) + Math.Round(0.251 * tb.FontSize);
            }
        }
        return tb;
    }

    /// <summary>
    /// CSS min-height on a text block: a TextBlock reports its text's height
    /// whatever MinHeight says, so the shortfall goes into its bottom padding.
    /// </summary>
    public static TextBlock MinBlockHeight(this TextBlock tb, double minHeight)
    {
        tb.Padding = new Thickness(tb.Padding.Left, tb.Padding.Top, tb.Padding.Right, minHeight);
        tb.SizeChanged += (_, _) =>
        {
            var content = tb.ActualHeight - tb.Padding.Bottom;
            var pad = Math.Max(0, minHeight - content);
            if (Math.Abs(pad - tb.Padding.Bottom) > 0.01)
            {
                tb.Padding = new Thickness(tb.Padding.Left, tb.Padding.Top, tb.Padding.Right, pad);
            }
        };
        return tb;
    }

    /// <summary>The CSS text-transform: uppercase plus letter-spacing in em, with the trailing space CSS adds.</summary>
    public static TextBlock Tracked(this TextBlock tb, double em)
    {
        // Chromium drops letter-spacing on cursive (Arabic) script, all but
        // the spaces': those runs keep it.
        if (string.IsNullOrEmpty(tb.Text) ? Cursive : tb.Text.Any(c => c is >= '؀' and <= 'ۿ'))
        {
            if (tb.Text.Contains(' '))
            {
                var spacing = (int)Math.Round(em * 1000);
                var text = tb.Text;
                tb.Inlines.Clear();
                foreach (var part in System.Text.RegularExpressions.Regex.Split(text, "( +)"))
                {
                    if (part.Length > 0)
                    {
                        tb.Inlines.Add(new Microsoft.UI.Xaml.Documents.Run { Text = part, CharacterSpacing = part[0] == ' ' ? spacing : 0 });
                    }
                }
            }
            return tb;
        }
        tb.CharacterSpacing = (int)Math.Round(em * 1000);
        // The logical end: XAML mirrors Margin.Right to the left under RTL, as CSS does.
        var m = tb.Margin;
        tb.Margin = new Thickness(m.Left, m.Top, m.Right + em * tb.FontSize, m.Bottom);
        return tb;
    }
}
