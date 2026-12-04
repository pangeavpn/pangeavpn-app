using System.Numerics;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Hosting;
using Microsoft.UI.Xaml.Media.Animation;
using Windows.Foundation;

namespace PangeaVPN.Controls;

/// <summary>
/// CSS transitions and keyframes as storyboards, with CSS's timing
/// functions, and the transforms XAML has no transition for, on the
/// composition layer.
/// </summary>
internal static class Motion
{
    public static readonly (double, double, double, double) Ease = (0.25, 0.1, 0.25, 1);
    public static readonly (double, double, double, double) EaseInOut = (0.42, 0, 0.58, 1);
    public static readonly (double, double, double, double) Linear = (0, 0, 1, 1);

    /// <summary>One property from its current value (or from) to a value, over ms with a cubic-bezier.</summary>
    public static DoubleAnimationUsingKeyFrames Tween(DependencyObject target, string property, double to, double ms,
        (double X1, double Y1, double X2, double Y2) curve, double? from = null, double delayMs = 0)
    {
        var anim = new DoubleAnimationUsingKeyFrames { BeginTime = TimeSpan.FromMilliseconds(delayMs), EnableDependentAnimation = true };
        if (from is { } f)
        {
            anim.KeyFrames.Add(new DiscreteDoubleKeyFrame { KeyTime = TimeSpan.Zero, Value = f });
        }
        anim.KeyFrames.Add(new SplineDoubleKeyFrame
        {
            KeyTime = TimeSpan.FromMilliseconds(ms),
            Value = to,
            KeySpline = new KeySpline { ControlPoint1 = new Point(curve.X1, curve.Y1), ControlPoint2 = new Point(curve.X2, curve.Y2) },
        });
        Storyboard.SetTarget(anim, target);
        Storyboard.SetTargetProperty(anim, property);
        return anim;
    }

    public static Storyboard Play(Action? completed, params Timeline[] parts)
    {
        var sb = new Storyboard();
        foreach (var p in parts)
        {
            sb.Children.Add(p);
        }
        if (completed is not null)
        {
            sb.Completed += (_, _) => completed();
        }
        sb.Begin();
        return sb;
    }

    /// <summary>@keyframes spin: a full turn every period, linear, forever.</summary>
    public static Storyboard Spin(DependencyObject rotate, double periodMs)
    {
        var anim = new DoubleAnimation
        {
            From = 0,
            To = 360,
            Duration = TimeSpan.FromMilliseconds(periodMs),
            RepeatBehavior = RepeatBehavior.Forever,
        };
        Storyboard.SetTarget(anim, rotate);
        Storyboard.SetTargetProperty(anim, "Angle");
        var sb = new Storyboard();
        sb.Children.Add(anim);
        sb.Begin();
        return sb;
    }

    /// <summary>cubic-bezier(x1, y1, x2, y2) at progress t (0..1), as CSS evaluates it.</summary>
    public static double Bezier(double x1, double y1, double x2, double y2, double t)
    {
        // Solve x(s) = t for s by Newton's method, then return y(s).
        double X(double s) => 3 * x1 * s * (1 - s) * (1 - s) + 3 * x2 * s * s * (1 - s) + s * s * s;
        double Y(double s) => 3 * y1 * s * (1 - s) * (1 - s) + 3 * y2 * s * s * (1 - s) + s * s * s;
        double Dx(double s) => 3 * x1 * (1 - s) * (1 - s) + 6 * (x2 - x1) * s * (1 - s) + 3 * (1 - x2) * s * s;
        var u = t;
        for (var i = 0; i < 8; i++)
        {
            var d = Dx(u);
            if (Math.Abs(d) < 1e-6)
            {
                break;
            }
            u = Math.Clamp(u - (X(u) - t) / d, 0, 1);
        }
        return Y(u);
    }

    /// <summary>
    /// A storyboard animating a double along a CSS cubic-bezier, sampled into
    /// linear key frames (XAML's KeySpline cannot overshoot; CSS's can).
    /// </summary>
    public static Storyboard Curve(DependencyObject target, string property, double from, double to, double ms,
        (double, double, double, double) bezier)
    {
        var frames = new DoubleAnimationUsingKeyFrames { EnableDependentAnimation = false };
        const int steps = 24;
        for (var i = 0; i <= steps; i++)
        {
            var t = (double)i / steps;
            var (x1, y1, x2, y2) = bezier;
            frames.KeyFrames.Add(new LinearDoubleKeyFrame
            {
                KeyTime = KeyTime.FromTimeSpan(TimeSpan.FromMilliseconds(ms * t)),
                Value = from + (to - from) * Bezier(x1, y1, x2, y2, t),
            });
        }
        Storyboard.SetTarget(frames, target);
        Storyboard.SetTargetProperty(frames, property);
        var sb = new Storyboard();
        sb.Children.Add(frames);
        return sb;
    }


    /// <summary>transform: scale(s) about the centre, over ms with CSS ease.</summary>
    public static void Scale(UIElement el, double to, double ms)
    {
        var visual = ElementCompositionPreview.GetElementVisual(el);
        var size = el.ActualSize;
        visual.CenterPoint = new Vector3(size.X / 2, size.Y / 2, 0);
        var c = visual.Compositor;
        var anim = c.CreateVector3KeyFrameAnimation();
        var ease = c.CreateCubicBezierEasingFunction(new Vector2(0.25f, 0.1f), new Vector2(0.25f, 1f));
        anim.InsertKeyFrame(1f, new Vector3((float)to, (float)to, 1), ease);
        anim.Duration = TimeSpan.FromMilliseconds(ms);
        visual.StartAnimation("Scale", anim);
    }
}
