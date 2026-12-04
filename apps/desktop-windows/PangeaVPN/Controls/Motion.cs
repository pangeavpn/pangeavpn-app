using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Media.Animation;
using Windows.Foundation;

namespace PangeaVPN.Controls;

/// <summary>CSS transitions and keyframes as storyboards, with CSS's timing functions.</summary>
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
}
