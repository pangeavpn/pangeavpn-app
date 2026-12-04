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

    /// <summary>The CSS text-transform: uppercase plus letter-spacing in em, with the trailing space CSS adds.</summary>
    public static TextBlock Tracked(this TextBlock tb, double em)
    {
        tb.CharacterSpacing = (int)Math.Round(em * 1000);
        // The logical end: XAML mirrors Margin.Right to the left under RTL, as CSS does.
        var m = tb.Margin;
        tb.Margin = new Thickness(m.Left, m.Top, m.Right + em * tb.FontSize, m.Bottom);
        return tb;
    }
}
