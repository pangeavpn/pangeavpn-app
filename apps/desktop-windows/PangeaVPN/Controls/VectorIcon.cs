using System.Globalization;
using System.Xml.Linq;
using Microsoft.UI;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Data;
using Microsoft.UI.Xaml.Markup;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Shapes;
using PangeaVPN.Core;
using Windows.Foundation;
using Windows.UI;

namespace PangeaVPN.Controls;

/// <summary>
/// Draws one of the renderer's inline SVGs (icons and flags from
/// view.vectors) as XAML shapes. currentColor follows <see cref="Control.Foreground"/>,
/// so hover and state colours reach the strokes the way CSS color did.
/// </summary>
public sealed class VectorIcon : UserControl
{
    public static readonly DependencyProperty IconProperty = DependencyProperty.Register(
        nameof(Icon), typeof(string), typeof(VectorIcon), new PropertyMetadata(null, (d, _) => ((VectorIcon)d).Rebuild()));

    public static readonly DependencyProperty FlagProperty = DependencyProperty.Register(
        nameof(Flag), typeof(string), typeof(VectorIcon), new PropertyMetadata(null, (d, _) => ((VectorIcon)d).Rebuild()));

    public static readonly DependencyProperty MarkupProperty = DependencyProperty.Register(
        nameof(Markup), typeof(string), typeof(VectorIcon), new PropertyMetadata(null, (d, _) => ((VectorIcon)d).Rebuild()));

    private readonly Viewbox box = new() { Stretch = Stretch.Uniform };

    public VectorIcon()
    {
        IsTabStop = false;
        Content = box;
        // CSS color inherits; a UserControl's Foreground does not. Follow the
        // nearest ContentPresenter (the button template's), whose Foreground
        // the visual states change, unless a colour was set on the icon.
        Loaded += (_, _) => FollowPresenterForeground();
        // Theme tokens (the globe's var(--pill-bg)) resolve per theme.
        ActualThemeChanged += (_, _) => Rebuild();
    }

    /// <summary>An icon name from vectors.json.</summary>
    public string? Icon
    {
        get => (string?)GetValue(IconProperty);
        set => SetValue(IconProperty, value);
    }

    /// <summary>An ISO-3166 alpha-2 country; unknown or empty draws the globe.</summary>
    public string? Flag
    {
        get => (string?)GetValue(FlagProperty);
        set => SetValue(FlagProperty, value);
    }

    /// <summary>Raw SVG markup, for one-off marks.</summary>
    public string? Markup
    {
        get => (string?)GetValue(MarkupProperty);
        set => SetValue(MarkupProperty, value);
    }

    private Func<Color, Color>? colorFilter;

    /// <summary>
    /// A CSS filter on the mark's own colours (grayscale, contrast,
    /// saturate: <see cref="ColorFilters"/>), applied to every literal fill
    /// and stroke as the filter's colour matrix would.
    /// </summary>
    public Func<Color, Color>? ColorFilter
    {
        get => colorFilter;
        set
        {
            colorFilter = value;
            Rebuild();
        }
    }

    private void FollowPresenterForeground()
    {
        if (!ReferenceEquals(ReadLocalValue(ForegroundProperty), DependencyProperty.UnsetValue))
        {
            return;
        }
        for (var p = VisualTreeHelper.GetParent(this); p is not null; p = VisualTreeHelper.GetParent(p))
        {
            if (p is ContentPresenter cp)
            {
                SetBinding(ForegroundProperty, new Binding { Source = cp, Path = new PropertyPath("Foreground") });
                return;
            }
            if (p is Control c)
            {
                SetBinding(ForegroundProperty, new Binding { Source = c, Path = new PropertyPath("Foreground") });
                return;
            }
        }
    }

    private void Rebuild()
    {
        string? markup = Markup;
        string? viewBox = null;
        if (markup is null && Icon is { } name)
        {
            markup = Vectors.Icon(name);
        }
        if (markup is null && Flag is not null)
        {
            markup = Vectors.FlagMarkup(Flag);
            viewBox = Vectors.FlagViewBox;
        }
        box.Child = markup is null ? null : SvgShapes.Build(markup, viewBox, this);
    }
}

/// <summary>
/// A small SVG-to-XAML translator for the renderer's marks: path, circle,
/// ellipse, rect, line and g, with fill, stroke, stroke-width, linecap,
/// linejoin, opacity, fill-opacity, dash arrays and translate/rotate
/// transforms. That is everything the renderer's icons and flags use.
/// </summary>
internal static class SvgShapes
{
    private sealed record Paint(string? Fill, string? Stroke, double StrokeWidth, string LineCap, string LineJoin, double Opacity, double FillOpacity, double[]? Dash);

    public static FrameworkElement Build(string markup, string? viewBox, Control colorSource)
    {
        var svg = XElement.Parse(WrapIfFragment(markup));
        var vb = (viewBox ?? (string?)svg.Attribute("viewBox") ?? "0 0 24 24").Split(' ', StringSplitOptions.RemoveEmptyEntries).Select(Num).ToArray();
        var canvas = new Canvas { Width = vb[2], Height = vb[3] };
        if (Math.Abs(vb[0]) > 1e-9 || Math.Abs(vb[1]) > 1e-9)
        {
            canvas.RenderTransform = new TranslateTransform { X = -vb[0], Y = -vb[1] };
        }
        // SVG initial values: fill black, no stroke, width 1, butt caps, miter joins.
        var initial = new Paint("#000", null, 1, "butt", "miter", 1, 1, null);
        Walk(svg, Inherit(initial, svg), canvas, null, colorSource);
        return canvas;
    }

    private static string WrapIfFragment(string markup) =>
        markup.TrimStart().StartsWith("<svg", StringComparison.Ordinal) ? markup : $"<svg>{markup}</svg>";

    private static Paint Inherit(Paint parent, XElement el)
    {
        string? Attr(string n) => (string?)el.Attribute(n);
        return parent with
        {
            Fill = Attr("fill") ?? parent.Fill,
            Stroke = Attr("stroke") ?? parent.Stroke,
            StrokeWidth = Attr("stroke-width") is { } w ? Num(w) : parent.StrokeWidth,
            LineCap = Attr("stroke-linecap") ?? parent.LineCap,
            LineJoin = Attr("stroke-linejoin") ?? parent.LineJoin,
            // opacity does not inherit; it multiplies down the tree.
            Opacity = Attr("opacity") is { } o ? Num(o) : 1,
            FillOpacity = Attr("fill-opacity") is { } fo ? Num(fo) : parent.FillOpacity,
            Dash = Attr("stroke-dasharray") is { } d ? d.Split([' ', ','], StringSplitOptions.RemoveEmptyEntries).Select(Num).ToArray() : parent.Dash,
        };
    }

    private static void Walk(XElement el, Paint paint, Panel parent, string? inherited, Control colorSource)
    {
        foreach (var child in el.Elements())
        {
            var p = Inherit(paint, child);
            var transform = Combine(inherited, (string?)child.Attribute("transform"));
            if (child.Name.LocalName == "g")
            {
                var group = new Canvas { Opacity = p.Opacity };
                parent.Children.Add(group);
                Walk(child, p with { Opacity = 1 }, group, transform, colorSource);
                continue;
            }
            var geometry = GeometryOf(child);
            if (geometry is null)
            {
                continue;
            }
            var fill = ResolvePaint(p.Fill, colorSource);
            var stroke = ResolvePaint(p.Stroke, colorSource);
            // fill-opacity applies to the fill alone: draw the fill on its own
            // when it is translucent, then the stroke over it.
            if (fill is not null && p.FillOpacity < 1)
            {
                parent.Children.Add(Shape(geometry(), fill, null, p, transform, p.Opacity * p.FillOpacity, colorSource));
                fill = null;
            }
            if (fill is not null || stroke is not null)
            {
                parent.Children.Add(Shape(geometry(), fill, stroke, p, transform, p.Opacity, colorSource));
            }
        }
    }

    private static Microsoft.UI.Xaml.Shapes.Path Shape(Geometry g, object? fill, object? stroke, Paint p, string? transform, double opacity, Control colorSource)
    {
        if (ParseTransform(transform) is { } t)
        {
            g.Transform = t;
        }
        var path = new Microsoft.UI.Xaml.Shapes.Path
        {
            Data = g,
            Opacity = opacity,
            StrokeThickness = p.StrokeWidth,
            StrokeMiterLimit = 4,
        };
        var cap = p.LineCap switch { "round" => PenLineCap.Round, "square" => PenLineCap.Square, _ => PenLineCap.Flat };
        path.StrokeStartLineCap = path.StrokeEndLineCap = path.StrokeDashCap = cap;
        path.StrokeLineJoin = p.LineJoin switch { "round" => PenLineJoin.Round, "bevel" => PenLineJoin.Bevel, _ => PenLineJoin.Miter };
        if (p.Dash is { Length: > 0 } dash && p.StrokeWidth > 0)
        {
            // XAML dashes are in multiples of the stroke width; SVG's are user units.
            var c = new DoubleCollection();
            foreach (var d in dash)
            {
                c.Add(d / p.StrokeWidth);
            }
            path.StrokeDashArray = c;
        }
        Apply(path, Microsoft.UI.Xaml.Shapes.Shape.FillProperty, fill, colorSource);
        Apply(path, Microsoft.UI.Xaml.Shapes.Shape.StrokeProperty, stroke, colorSource);
        return path;
    }

    private static readonly object CurrentColor = new();

    private static void Apply(FrameworkElement target, DependencyProperty prop, object? paint, Control colorSource)
    {
        if (paint == CurrentColor)
        {
            target.SetBinding(prop, new Binding { Source = colorSource, Path = new PropertyPath("Foreground") });
        }
        else if (paint is Brush b)
        {
            target.SetValue(prop, b);
        }
    }

    private static object? ResolvePaint(string? value, Control colorSource)
    {
        if (value is null || value == "none")
        {
            return null;
        }
        if (value == "currentColor")
        {
            return CurrentColor;
        }
        if (value.StartsWith("var(--", StringComparison.Ordinal))
        {
            // var(--pill-bg) -> the PillBg token, for the current theme.
            var token = string.Concat(value[6..^1].Split('-').Select(s => char.ToUpperInvariant(s[0]) + s[1..]));
            if (colorSource.Resources.TryGetValue(token, out var local) && local is Brush lb)
            {
                return lb;
            }
            return new SolidColorBrush(Theme.ThemeManager.Token(token));
        }
        var color = ParseColor(value);
        return new SolidColorBrush(colorSource is VectorIcon { ColorFilter: { } filter } ? filter(color) : color);
    }

    public static Color ParseColor(string value)
    {
        var v = value.Trim();
        if (v.StartsWith('#'))
        {
            var hex = v[1..];
            if (hex.Length == 3)
            {
                hex = string.Concat(hex.Select(ch => $"{ch}{ch}"));
            }
            var rgb = uint.Parse(hex, NumberStyles.HexNumber, CultureInfo.InvariantCulture);
            return Color.FromArgb(255, (byte)(rgb >> 16), (byte)(rgb >> 8), (byte)rgb);
        }
        return v switch
        {
            "white" => Colors.White,
            "black" => Colors.Black,
            _ => Colors.Black,
        };
    }

    private static Func<Geometry>? GeometryOf(XElement el)
    {
        double A(string n, double fallback = 0) => el.Attribute(n) is { } a ? Num((string)a) : fallback;
        switch (el.Name.LocalName)
        {
            case "path":
                var d = (string?)el.Attribute("d");
                if (string.IsNullOrWhiteSpace(d))
                {
                    return null;
                }
                // F1: SVG's nonzero fill rule (XAML path markup defaults to even-odd).
                return () => (Geometry)XamlBindingHelper.ConvertValue(typeof(Geometry), "F1 " + SvgPathData.ToXaml(d));
            case "circle":
                {
                    double cx = A("cx"), cy = A("cy"), r = A("r");
                    return () => new EllipseGeometry { Center = new Point(cx, cy), RadiusX = r, RadiusY = r };
                }
            case "ellipse":
                {
                    double cx = A("cx"), cy = A("cy"), rx = A("rx"), ry = A("ry");
                    return () => new EllipseGeometry { Center = new Point(cx, cy), RadiusX = rx, RadiusY = ry };
                }
            case "rect":
                {
                    double x = A("x"), y = A("y"), w = A("width"), h = A("height");
                    double rx = el.Attribute("rx") is null ? A("ry") : A("rx");
                    double ry = el.Attribute("ry") is null ? rx : A("ry");
                    if (rx > 0 || ry > 0)
                    {
                        // RectangleGeometry has no corner radius: draw it as a path.
                        return () => (Geometry)XamlBindingHelper.ConvertValue(typeof(Geometry), "F1 " + RoundedRect(x, y, w, h, Math.Min(rx, w / 2), Math.Min(ry, h / 2)));
                    }
                    return () => new RectangleGeometry { Rect = new Rect(x, y, w, h) };
                }
            case "line":
                {
                    double x1 = A("x1"), y1 = A("y1"), x2 = A("x2"), y2 = A("y2");
                    return () => new LineGeometry { StartPoint = new Point(x1, y1), EndPoint = new Point(x2, y2) };
                }
            default:
                return null;
        }
    }

    private static string RoundedRect(double x, double y, double w, double h, double rx, double ry)
    {
        string F(double v) => v.ToString("R", CultureInfo.InvariantCulture);
        return $"M{F(x + rx)},{F(y)} H{F(x + w - rx)} A{F(rx)},{F(ry)} 0 0 1 {F(x + w)},{F(y + ry)} V{F(y + h - ry)} " +
               $"A{F(rx)},{F(ry)} 0 0 1 {F(x + w - rx)},{F(y + h)} H{F(x + rx)} A{F(rx)},{F(ry)} 0 0 1 {F(x)},{F(y + h - ry)} " +
               $"V{F(y + ry)} A{F(rx)},{F(ry)} 0 0 1 {F(x + rx)},{F(y)} Z";
    }

    private static Transform? ParseTransform(string? value)
    {
        if (string.IsNullOrWhiteSpace(value))
        {
            return null;
        }
        var group = new TransformGroup();
        foreach (System.Text.RegularExpressions.Match m in System.Text.RegularExpressions.Regex.Matches(value, @"(\w+)\(([^)]*)\)"))
        {
            var args = m.Groups[2].Value.Split([' ', ','], StringSplitOptions.RemoveEmptyEntries).Select(Num).ToArray();
            switch (m.Groups[1].Value)
            {
                case "translate":
                    group.Children.Add(new TranslateTransform { X = args[0], Y = args.Length > 1 ? args[1] : 0 });
                    break;
                case "rotate":
                    group.Children.Add(new RotateTransform { Angle = args[0], CenterX = args.Length > 2 ? args[1] : 0, CenterY = args.Length > 2 ? args[2] : 0 });
                    break;
                case "scale":
                    group.Children.Add(new ScaleTransform { ScaleX = args[0], ScaleY = args.Length > 1 ? args[1] : args[0] });
                    break;
            }
        }
        // SVG applies the list right to left to the point; a TransformGroup
        // applies its children first to last, so reverse.
        var ordered = new TransformGroup();
        foreach (var t in group.Children.Reverse())
        {
            ordered.Children.Add(t);
        }
        return ordered;
    }

    // Transform lists compose as text: SVG reads "outer inner" right to left,
    // so the element's own transform applies first, then its groups'.
    private static string? Combine(string? outer, string? inner) =>
        outer is null ? inner : inner is null ? outer : outer + " " + inner;

    internal static double Num(string s) => double.Parse(s.Trim(), NumberStyles.Float, CultureInfo.InvariantCulture);
}

/// <summary>
/// CSS filter functions as colour matrices, on sRGB values as Chromium
/// applies them (Filter Effects: grayscale(), contrast()).
/// </summary>
internal static class ColorFilters
{
    /// <summary>filter: grayscale(1) contrast(1.1) (a ledger row's flag at rest).</summary>
    public static Color GrayscaleContrast(Color c)
    {
        var l = 0.2126 * c.R + 0.7152 * c.G + 0.0722 * c.B;
        var v = Contrast(l, 1.1);
        return Color.FromArgb(c.A, v, v, v);
    }

    private static byte Contrast(double v, double amount) => Clamp((v / 255 - 0.5) * amount * 255 + 127.5);

    private static byte Clamp(double v) => (byte)Math.Round(Math.Min(Math.Max(v, 0), 255));
}
