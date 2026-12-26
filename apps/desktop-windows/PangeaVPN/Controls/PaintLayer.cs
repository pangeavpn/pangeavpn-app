using System.Runtime.InteropServices.WindowsRuntime;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Imaging;
using PangeaVPN.Theme;
using Windows.UI;

namespace PangeaVPN.Controls;

/// <summary>
/// Paints CSS effects XAML has no brush for (layered radial gradients, dot
/// patterns, blurred box-shadows) pixel by pixel into a bitmap at the
/// window's device scale. Paint gets the logical (CSS px) centre of each
/// device pixel and returns a premultiplied colour, as Chromium samples a
/// gradient. The layer repaints when it is resized, when the scale changes
/// and when the theme or accent changes.
/// </summary>
public sealed class PaintLayer : UserControl
{
    /// <summary>A premultiplied RGBA colour, each channel 0..1.</summary>
    public readonly record struct Px(double R, double G, double B, double A)
    {
        public static readonly Px Clear = new(0, 0, 0, 0);

        public static Px Of(Color c, double alpha = 1)
        {
            var a = c.A / 255.0 * alpha;
            return new Px(c.R / 255.0 * a, c.G / 255.0 * a, c.B / 255.0 * a, a);
        }

        /// <summary>Source-over: this drawn on top of below.</summary>
        public Px Over(Px below) =>
            new(R + below.R * (1 - A), G + below.G * (1 - A), B + below.B * (1 - A), A + below.A * (1 - A));
    }

    /// <summary>
    /// Paint(width, height) runs once per repaint, on the UI thread, and
    /// returns the per-pixel function (x, y) in logical pixels. Look theme
    /// colours up in Paint, not per pixel: resource lookups are slow.
    /// </summary>
    public Func<double, double, Func<double, double, Px>>? Paint { get; set; }

    private readonly Image image = new() { Stretch = Stretch.Fill };

    public PaintLayer()
    {
        IsHitTestVisible = false;
        // CSS backgrounds don't mirror in RTL; neither does this layer.
        FlowDirection = FlowDirection.LeftToRight;
        // A CSS background or shadow: nothing a screen reader is to stop on.
        Microsoft.UI.Xaml.Automation.AutomationProperties.SetAccessibilityView(image, Microsoft.UI.Xaml.Automation.Peers.AccessibilityView.Raw);
        Content = image;
        SizeChanged += (_, _) => Repaint();
        Loaded += (_, _) =>
        {
            XamlRoot.Changed += OnRootChanged;
            ThemeManager.Changed += Repaint;
            Repaint();
        };
        Unloaded += (_, _) =>
        {
            if (XamlRoot is not null)
            {
                XamlRoot.Changed -= OnRootChanged;
            }
            ThemeManager.Changed -= Repaint;
        };
    }

    private double paintedScale;

    // A background takes the size its parent gives it and asks for none: if
    // the bitmap's own size counted, each repaint would grow the layout,
    // which would repaint a bigger bitmap, and so on without end.
    protected override Windows.Foundation.Size MeasureOverride(Windows.Foundation.Size availableSize)
    {
        image.Measure(new Windows.Foundation.Size(0, 0));
        return new Windows.Foundation.Size(0, 0);
    }

    protected override Windows.Foundation.Size ArrangeOverride(Windows.Foundation.Size finalSize)
    {
        image.Arrange(new Windows.Foundation.Rect(0, 0, finalSize.Width, finalSize.Height));
        return finalSize;
    }

    private void OnRootChanged(XamlRoot sender, XamlRootChangedEventArgs args)
    {
        if (Math.Abs(sender.RasterizationScale - paintedScale) > 0.001)
        {
            Repaint();
        }
    }

    public void Repaint()
    {
        if (Paint is null || XamlRoot is null || ActualWidth <= 0 || ActualHeight <= 0)
        {
            return;
        }
        var scale = XamlRoot.RasterizationScale;
        paintedScale = scale;
        var w = ActualWidth;
        var h = ActualHeight;
        var pw = Math.Max(1, (int)Math.Round(w * scale));
        var ph = Math.Max(1, (int)Math.Round(h * scale));
        var bmp = new WriteableBitmap(pw, ph);
        var data = new byte[pw * ph * 4];
        var pixel = Paint(w, h);
        for (var py = 0; py < ph; py++)
        {
            var y = (py + 0.5) / scale;
            for (var px = 0; px < pw; px++)
            {
                var c = pixel((px + 0.5) / scale, y);
                var i = (py * pw + px) * 4;
                data[i] = Byte(c.B);
                data[i + 1] = Byte(c.G);
                data[i + 2] = Byte(c.R);
                data[i + 3] = Byte(c.A);
            }
        }
        using (var s = bmp.PixelBuffer.AsStream())
        {
            s.Write(data, 0, data.Length);
        }
        bmp.Invalidate();
        image.Source = bmp;
    }

    private static byte Byte(double v) => (byte)Math.Clamp(Math.Round(v * 255), 0, 255);

    /// <summary>The standard normal CDF.</summary>
    public static double Phi(double x) => 0.5 * (1 + Erf(x / Math.Sqrt(2)));

    // Abramowitz and Stegun 7.1.26: |error| < 1.5e-7, far below a colour step.
    private static double Erf(double x)
    {
        var sign = Math.Sign(x);
        x = Math.Abs(x);
        var t = 1 / (1 + 0.3275911 * x);
        var y = 1 - ((((1.061405429 * t - 1.453152027) * t + 1.421413741) * t - 0.284496736) * t + 0.254829592) * t * Math.Exp(-x * x);
        return sign * y;
    }

    /// <summary>
    /// Coverage of a CSS box-shadow at (x, y): the rectangle [x0,x1]x[y0,y1]
    /// (after offset and spread) blurred by a CSS blur radius, which
    /// Chromium draws as a Gaussian with sigma = blur / 2.
    /// </summary>
    public static double ShadowCoverage(double x, double y, double x0, double y0, double x1, double y1, double blur)
    {
        if (blur <= 0)
        {
            return x >= x0 && x < x1 && y >= y0 && y < y1 ? 1 : 0;
        }
        var s = blur / 2;
        return (Phi((x - x0) / s) - Phi((x - x1) / s)) * (Phi((y - y0) / s) - Phi((y - y1) / s));
    }
}

/// <summary>
/// An outer CSS box-shadow behind an element: put it in the same grid cell
/// with Margin = -Extent. Properties can be set from visual states, as the
/// :hover rules change the shadow.
/// </summary>
public sealed class BoxShadow : UserControl
{
    public const double Extent = 48;

    private readonly PaintLayer layer = new();

    public BoxShadow()
    {
        IsHitTestVisible = false;
        Margin = new Thickness(-Extent);
        Content = layer;
        layer.Paint = PaintShadow;
    }

    public static readonly DependencyProperty OffsetXProperty = Register(nameof(OffsetX), 0.0);
    public static readonly DependencyProperty OffsetYProperty = Register(nameof(OffsetY), 0.0);
    public static readonly DependencyProperty BlurProperty = Register(nameof(Blur), 0.0);
    public static readonly DependencyProperty SpreadProperty = Register(nameof(Spread), 0.0);
    public static readonly DependencyProperty ShadowOpacityProperty = Register(nameof(ShadowOpacity), 1.0);
    public static readonly DependencyProperty UseAccentProperty = Register(nameof(UseAccent), true);
    public static readonly DependencyProperty AccentGlowProperty = Register(nameof(AccentGlow), false);

    /// <summary>The horizontal offset, physical (the layer is drawn left to right).</summary>
    public double OffsetX { get => (double)GetValue(OffsetXProperty); set => SetValue(OffsetXProperty, value); }
    public double OffsetY { get => (double)GetValue(OffsetYProperty); set => SetValue(OffsetYProperty, value); }
    public double Blur { get => (double)GetValue(BlurProperty); set => SetValue(BlurProperty, value); }
    public double Spread { get => (double)GetValue(SpreadProperty); set => SetValue(SpreadProperty, value); }
    public double ShadowOpacity { get => (double)GetValue(ShadowOpacityProperty); set => SetValue(ShadowOpacityProperty, value); }
    /// <summary>The accent (rgb(var(--accent-rgb) / a)); otherwise black.</summary>
    public bool UseAccent { get => (bool)GetValue(UseAccentProperty); set => SetValue(UseAccentProperty, value); }
    /// <summary>var(--accent-glow): the accent at 0.15, or 0.10 in the light theme, times ShadowOpacity.</summary>
    public bool AccentGlow { get => (bool)GetValue(AccentGlowProperty); set => SetValue(AccentGlowProperty, value); }

    public static readonly DependencyProperty TintProperty = Register(nameof(Tint), Color.FromArgb(0, 0, 0, 0));

    /// <summary>A fixed shadow colour (a toast's red or green); when opaque it replaces the accent or black.</summary>
    public Color Tint { get => (Color)GetValue(TintProperty); set => SetValue(TintProperty, value); }

    public static readonly DependencyProperty ShapeRadiusProperty = Register(nameof(ShapeRadius), 0.0);

    /// <summary>
    /// The box's border-radius. 0 blurs the exact rectangle; above that the
    /// coverage is the Gaussian of the distance to the rounded shape, which
    /// is exact along the edges and close at the corners.
    /// </summary>
    public double ShapeRadius { get => (double)GetValue(ShapeRadiusProperty); set => SetValue(ShapeRadiusProperty, value); }

    public static readonly DependencyProperty KnockoutRadiusProperty = Register(nameof(KnockoutRadius), -1.0);

    /// <summary>
    /// CSS paints an outer shadow only outside the border box. Behind an opaque
    /// box that doesn't show; behind a see-through one (a toast) it does, so
    /// with a radius of 0 or more the box's own rounded area is left clear.
    /// </summary>
    public double KnockoutRadius { get => (double)GetValue(KnockoutRadiusProperty); set => SetValue(KnockoutRadiusProperty, value); }

    private static DependencyProperty Register(string name, object value) =>
        DependencyProperty.Register(name, value.GetType(), typeof(BoxShadow),
            new PropertyMetadata(value, (d, _) => ((BoxShadow)d).layer.Repaint()));

    private Func<double, double, PaintLayer.Px> PaintShadow(double w, double h)
    {
        var e = Extent;
        double x0 = e + OffsetX - Spread, y0 = e + OffsetY - Spread, x1 = w - e + OffsetX + Spread, y1 = h - e + OffsetY + Spread;
        double blur = Blur, opacity = ShadowOpacity * (AccentGlow ? (ThemeManager.IsLight ? 0.10 : 0.15) : 1);
        var color = Tint.A > 0 ? Tint : UseAccent ? ThemeManager.AccentColor : Colors.Black;
        Func<double, double, double> cover = (x, y) => PaintLayer.ShadowCoverage(x, y, x0, y0, x1, y1, blur);
        if (ShapeRadius > 0)
        {
            var sr = Math.Min(ShapeRadius + Spread, Math.Min(x1 - x0, y1 - y0) / 2);
            var s = Math.Max(blur / 2, 0.01);
            cover = (x, y) => PaintLayer.Phi(-RoundedDistance(x, y, x0, y0, x1, y1, sr) / s);
        }
        var r = KnockoutRadius;
        if (r < 0)
        {
            return (x, y) => PaintLayer.Px.Of(color, opacity * cover(x, y));
        }
        // The box itself: e..w-e by e..h-e, rounded by r; outside() is 0 inside, 1 a pixel out.
        double bx0 = e, by0 = e, bx1 = w - e, by1 = h - e;
        r = Math.Min(r, Math.Min(bx1 - bx0, by1 - by0) / 2);
        double Outside(double x, double y)
        {
            var dx = Math.Max(Math.Max(bx0 + r - x, x - (bx1 - r)), 0);
            var dy = Math.Max(Math.Max(by0 + r - y, y - (by1 - r)), 0);
            var d = Math.Sqrt(dx * dx + dy * dy) - r;
            if (dx <= 0 && dy <= 0)
            {
                d = Math.Max(Math.Max(bx0 - x, x - bx1), Math.Max(by0 - y, y - by1));
            }
            return Math.Clamp(d + 0.5, 0, 1);
        }
        return (x, y) => PaintLayer.Px.Of(color, opacity * Outside(x, y) * cover(x, y));
    }

    /// <summary>Signed distance from (x, y) to a rounded rectangle: negative inside.</summary>
    private static double RoundedDistance(double x, double y, double x0, double y0, double x1, double y1, double r)
    {
        double cx = (x0 + x1) / 2, cy = (y0 + y1) / 2;
        double qx = Math.Abs(x - cx) - ((x1 - x0) / 2 - r), qy = Math.Abs(y - cy) - ((y1 - y0) / 2 - r);
        var outside = Math.Sqrt(Math.Pow(Math.Max(qx, 0), 2) + Math.Pow(Math.Max(qy, 0), 2));
        return outside + Math.Min(Math.Max(qx, qy), 0) - r;
    }

    private static class Colors
    {
        public static readonly Color Black = Color.FromArgb(255, 0, 0, 0);
    }
}
