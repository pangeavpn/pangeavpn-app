using System.Text.Json;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Markup;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Animation;
using Microsoft.UI.Xaml.Shapes;
using Path = Microsoft.UI.Xaml.Shapes.Path;
using PangeaVPN.Core;
using PangeaVPN.Theme;
using Windows.Foundation;
using Windows.UI;

namespace PangeaVPN.Controls;

/// <summary>
/// The continental-drift map (driftMap.ts + the .drift-* rules in styles.css).
/// Geometry comes from the core's view.driftMap; plate position and colour
/// follow the connection state with the CSS transitions' timings.
/// </summary>
public sealed class DriftMapView : UserControl
{
    private static JsonElement? map;

    private readonly Canvas canvas = new() { Width = 800, Height = 800 };
    private readonly SolidColorBrush ink = new();
    private readonly List<(CompositeTransform Transform, double DX, double DY, double DR)> plates = [];
    private readonly Storyboard orbitSpin = new() { RepeatBehavior = RepeatBehavior.Forever };
    private Storyboard? loginDrift;
    private string state = "";
    private bool offline;
    private bool built;

    /// <summary>Login draws the plates breathing in and out, accent-coloured and glowing.</summary>
    public bool LoginMode { get; set; }

    public DriftMapView()
    {
        IsHitTestVisible = false;
        Content = new Viewbox { Stretch = Stretch.Uniform, Child = canvas };
        Loaded += (_, _) => Build();
        ActualThemeChanged += (_, _) => ApplyColor(animate: false);
        ThemeManager.Changed += () => DispatcherQueue?.TryEnqueue(() => ApplyColor(animate: false));
    }

    public static void Load(CoreClient core) => map = core.Call("view.driftMap");

    private static double D(JsonElement e, string name) => e.GetProperty(name).GetDouble();

    private void Build()
    {
        if (built || map is not { } m)
        {
            return;
        }
        built = true;
        var style = m.GetProperty("style");

        // Graticule: <g stroke="currentColor" stroke-width="0.75" opacity="0.16">.
        var graticule = new Canvas { Opacity = D(style, "graticuleOpacity") };
        var gs = D(style, "graticuleStroke");
        foreach (var c in m.GetProperty("graticuleCircles").EnumerateArray())
        {
            graticule.Children.Add(StrokeOnly(new EllipseGeometry { Center = new Point(D(c, "cx"), D(c, "cy")), RadiusX = D(c, "r"), RadiusY = D(c, "r") }, gs));
        }
        foreach (var e in m.GetProperty("graticuleEllipses").EnumerateArray())
        {
            graticule.Children.Add(StrokeOnly(new EllipseGeometry { Center = new Point(D(e, "cx"), D(e, "cy")), RadiusX = D(e, "rx"), RadiusY = D(e, "ry") }, gs));
        }
        foreach (var l in m.GetProperty("graticuleLines").EnumerateArray())
        {
            graticule.Children.Add(StrokeOnly(Line(l), gs));
        }
        canvas.Children.Add(graticule);

        // The dashed orbit turns once every 90s around the map's centre.
        var o = m.GetProperty("orbit");
        var orbit = StrokeOnly(new EllipseGeometry { Center = new Point(D(o, "cx"), D(o, "cy")), RadiusX = D(o, "r"), RadiusY = D(o, "r") }, D(style, "orbitStroke"));
        orbit.Opacity = D(style, "orbitOpacity");
        var dash = style.GetProperty("orbitDash");
        orbit.StrokeDashArray = [dash[0].GetDouble() / orbit.StrokeThickness, dash[1].GetDouble() / orbit.StrokeThickness];
        var spin = new RotateTransform { CenterX = D(o, "cx"), CenterY = D(o, "cy") };
        orbit.RenderTransform = spin;
        canvas.Children.Add(orbit);
        var turn = new DoubleAnimation { From = 0, To = 360, Duration = TimeSpan.FromMilliseconds(style.GetProperty("orbitPeriodMs").GetInt32()), EnableDependentAnimation = true };
        Storyboard.SetTarget(turn, spin);
        Storyboard.SetTargetProperty(turn, "Angle");
        orbitSpin.Children.Add(turn);

        foreach (var f in m.GetProperty("fragments").EnumerateArray())
        {
            var plate = new Canvas();
            var outline = (Geometry)XamlBindingHelper.ConvertValue(typeof(Geometry), "F1 " + SvgPathData.ToXaml(f.GetProperty("d").GetString()!));
            var bounds = outline.Bounds;

            // Translucent fill under the stroke: fill-opacity 0.05.
            plate.Children.Add(new Path { Data = outline, Fill = ink, Opacity = D(style, "fragFillOpacity") });
            var edge = StrokeOnly((Geometry)XamlBindingHelper.ConvertValue(typeof(Geometry), "F1 " + SvgPathData.ToXaml(f.GetProperty("d").GetString()!)), D(style, "fragStroke"));
            edge.StrokeLineJoin = PenLineJoin.Round;
            plate.Children.Add(edge);

            if (f.TryGetProperty("ridge", out var ridge) && ridge.GetString() is { Length: > 0 } rd)
            {
                var r = StrokeOnly((Geometry)XamlBindingHelper.ConvertValue(typeof(Geometry), "F1 " + SvgPathData.ToXaml(rd)), D(style, "ridgeStroke"));
                r.Opacity = D(style, "ridgeOpacity");
                plate.Children.Add(r);
                bounds = Union(bounds, r.Data.Bounds);
            }

            var dots = new Canvas { Opacity = D(style, "stippleOpacity") };
            var rr = D(style, "stippleRadius");
            foreach (var p in f.GetProperty("stipple").EnumerateArray())
            {
                var c = new Point(p[0].GetDouble(), p[1].GetDouble());
                dots.Children.Add(new Path { Data = new EllipseGeometry { Center = c, RadiusX = rr, RadiusY = rr }, Fill = ink });
                bounds = Union(bounds, new Rect(c.X - rr, c.Y - rr, 2 * rr, 2 * rr));
            }
            plate.Children.Add(dots);

            // transform-box: fill-box; transform-origin: center.
            var t = new CompositeTransform { CenterX = bounds.X + bounds.Width / 2, CenterY = bounds.Y + bounds.Height / 2 };
            plate.RenderTransform = t;
            var drift = f.GetProperty("drift");
            plates.Add((t, D(drift, "dx"), D(drift, "dy"), D(drift, "dr")));
            canvas.Children.Add(plate);
        }

        var rose = new Canvas { Opacity = D(style, "roseOpacity") };
        foreach (var l in m.GetProperty("roseLines").EnumerateArray())
        {
            rose.Children.Add(StrokeOnly(Line(l), D(style, "roseStroke")));
        }
        var rc = m.GetProperty("roseCircle");
        rose.Children.Add(StrokeOnly(new EllipseGeometry { Center = new Point(D(rc, "cx"), D(rc, "cy")), RadiusX = D(rc, "r"), RadiusY = D(rc, "r") }, D(style, "roseStroke")));
        var rdot = m.GetProperty("roseDot");
        rose.Children.Add(new Path { Data = new EllipseGeometry { Center = new Point(D(rdot, "cx"), D(rdot, "cy")), RadiusX = D(rdot, "r"), RadiusY = D(rdot, "r") }, Fill = ink });
        canvas.Children.Add(rose);

        orbitSpin.Begin();
        if (LoginMode)
        {
            StartLoginDrift();
        }
        else
        {
            ApplyDrift(animate: false);
        }
        ApplyColor(animate: false);
    }

    private Path StrokeOnly(Geometry g, double width) => new()
    {
        Data = g,
        Stroke = ink,
        StrokeThickness = width,
        StrokeStartLineCap = PenLineCap.Round,
        StrokeEndLineCap = PenLineCap.Round,
        StrokeDashCap = PenLineCap.Round,
    };

    private static LineGeometry Line(JsonElement l) =>
        new() { StartPoint = new Point(D(l, "x1"), D(l, "y1")), EndPoint = new Point(D(l, "x2"), D(l, "y2")) };

    private static Rect Union(Rect a, Rect b)
    {
        var x = Math.Min(a.X, b.X);
        var y = Math.Min(a.Y, b.Y);
        return new Rect(x, y, Math.Max(a.X + a.Width, b.X + b.Width) - x, Math.Max(a.Y + a.Height, b.Y + b.Height) - y);
    }

    /// <summary>body[data-state] and body[data-offline], as the renderer set them.</summary>
    public void SetState(string newState, bool isOffline)
    {
        if (newState == state && isOffline == offline)
        {
            return;
        }
        state = newState;
        offline = isOffline;
        if (!built)
        {
            return;
        }
        if (!LoginMode)
        {
            ApplyDrift(animate: true);
        }
        ApplyColor(animate: true);
    }

    // Plate position is the connection state: the transition carries the meaning.
    private double DriftFactor => state switch
    {
        "CONNECTED" => 0,
        "CONNECTING" => 0.12,
        "DISCONNECTED" or "DISCONNECTING" or "ERROR" or "KILL_SWITCH" => 1,
        _ => 0,
    };

    private static readonly KeySpline DriftEase = new() { ControlPoint1 = new Point(0.32, 0.72), ControlPoint2 = new Point(0, 1) };
    private static readonly KeySpline CssEase = new() { ControlPoint1 = new Point(0.25, 0.1), ControlPoint2 = new Point(0.25, 1) };

    private Storyboard? driftStory;

    private void ApplyDrift(bool animate)
    {
        var k = DriftFactor;
        driftStory?.Stop();
        if (!animate)
        {
            foreach (var (t, dx, dy, dr) in plates)
            {
                t.TranslateX = dx * k;
                t.TranslateY = dy * k;
                t.Rotation = dr * k;
            }
            return;
        }
        var sb = new Storyboard();
        foreach (var (t, dx, dy, dr) in plates)
        {
            sb.Children.Add(Spline(t, "TranslateX", t.TranslateX, dx * k, 1400, DriftEase));
            sb.Children.Add(Spline(t, "TranslateY", t.TranslateY, dy * k, 1400, DriftEase));
            sb.Children.Add(Spline(t, "Rotation", t.Rotation, dr * k, 1400, DriftEase));
        }
        driftStory = sb;
        sb.Completed += (_, _) =>
        {
            foreach (var (t, dx, dy, dr) in plates)
            {
                t.TranslateX = dx * k;
                t.TranslateY = dy * k;
                t.Rotation = dr * k;
            }
        };
        sb.Begin();
    }

    private static DoubleAnimationUsingKeyFrames Spline(DependencyObject target, string prop, double from, double to, int ms, KeySpline ease)
    {
        var a = new DoubleAnimationUsingKeyFrames { EnableDependentAnimation = true };
        a.KeyFrames.Add(new DiscreteDoubleKeyFrame { KeyTime = TimeSpan.Zero, Value = from });
        a.KeyFrames.Add(new SplineDoubleKeyFrame { KeyTime = TimeSpan.FromMilliseconds(ms), Value = to, KeySpline = Clone(ease) });
        Storyboard.SetTarget(a, target);
        Storyboard.SetTargetProperty(a, prop);
        return a;
    }

    private static KeySpline Clone(KeySpline k) => new() { ControlPoint1 = k.ControlPoint1, ControlPoint2 = k.ControlPoint2 };

    // .login-map .drift-frag: login-drift 9s cubic-bezier(0.45, 0, 0.55, 1)
    // infinite alternate, between 0.55 and 0.08 of each plate's drift.
    private void StartLoginDrift()
    {
        var ease = new KeySpline { ControlPoint1 = new Point(0.45, 0), ControlPoint2 = new Point(0.55, 1) };
        loginDrift = new Storyboard { AutoReverse = true, RepeatBehavior = RepeatBehavior.Forever };
        foreach (var (t, dx, dy, dr) in plates)
        {
            loginDrift.Children.Add(Spline(t, "TranslateX", dx * 0.55, dx * 0.08, 9000, ease));
            loginDrift.Children.Add(Spline(t, "TranslateY", dy * 0.55, dy * 0.08, 9000, ease));
            loginDrift.Children.Add(Spline(t, "Rotation", dr * 0.55, dr * 0.08, 9000, ease));
        }
        loginDrift.Begin();
    }

    private Storyboard? colorStory;

    private void ApplyColor(bool animate)
    {
        if (!built)
        {
            return;
        }
        var (color, opacity) = Target();
        colorStory?.Stop();
        if (!animate)
        {
            ink.Color = color;
            Opacity = opacity;
            return;
        }
        // transition: color 700ms ease, opacity 700ms ease
        var sb = new Storyboard();
        var ca = new ColorAnimationUsingKeyFrames();
        ca.KeyFrames.Add(new DiscreteColorKeyFrame { KeyTime = TimeSpan.Zero, Value = ink.Color });
        ca.KeyFrames.Add(new SplineColorKeyFrame { KeyTime = TimeSpan.FromMilliseconds(700), Value = color, KeySpline = Clone(CssEase) });
        Storyboard.SetTarget(ca, ink);
        Storyboard.SetTargetProperty(ca, "Color");
        sb.Children.Add(ca);
        sb.Children.Add(Spline(this, "Opacity", Opacity, opacity, 700, CssEase));
        sb.Completed += (_, _) =>
        {
            ink.Color = color;
            Opacity = opacity;
        };
        colorStory = sb;
        sb.Begin();
    }

    private (Color, double) Target()
    {
        if (LoginMode)
        {
            return (ThemeManager.AccentColor, 1);
        }
        if (offline)
        {
            return (ThemeManager.Token("WarningColor"), 0.55);
        }
        return state switch
        {
            "DISCONNECTED" or "DISCONNECTING" => (ThemeManager.Token("TextMutedColor"), 0.5),
            "CONNECTING" => (ThemeManager.AccentColor, 0.85),
            "CONNECTED" => (ThemeManager.Token("SuccessColor"), 1),
            "ERROR" => (ThemeManager.Token("DangerColor"), 0.55),
            "KILL_SWITCH" => (ThemeManager.Token("WarningColor"), 0.55),
            _ => (ThemeManager.AccentColor, 1),
        };
    }
}
