using System;
using System.Diagnostics;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;

namespace PangeaVPN.Controls;

/// <summary>
/// glide.go for a scroll viewer the shell moves itself (the settings rail
/// following its pane, a jump to a section): the offset is an end effector
/// reaching for a target, and a critically damped spring solves its motion
/// each frame, so it eases in, never overshoots, and a new target
/// mid-flight keeps its velocity instead of restarting. It steps only while
/// it moves.
/// </summary>
internal sealed class ScrollGlide(ScrollViewer scroller)
{
    private const double Omega = 14.0; // rad/s: settles in about a third of a second
    private const double Rest = 0.5; // px

    private double pos, vel, target;
    private long last;
    private bool moving;

    /// <summary>glideTo: scrolls to top, held to the scroller's travel.</summary>
    public void To(double top)
    {
        top = Math.Max(Math.Min(top, Math.Max(scroller.ScrollableHeight, 0)), 0);
        if (!moving)
        {
            // At rest: start from where it really is (it may have been
            // scrolled by hand).
            pos = scroller.VerticalOffset;
            vel = 0;
            if (Math.Abs(top - pos) < Rest)
            {
                if (Math.Abs(top - scroller.VerticalOffset) > 0.01)
                {
                    scroller.ChangeView(null, Math.Round(top), null, disableAnimation: true);
                }
                return;
            }
            last = Stopwatch.GetTimestamp();
            moving = true;
            CompositionTarget.Rendering += Tick;
        }
        target = top;
    }

    /// <summary>stopGlides: parks the spring (the overlay closed).</summary>
    public void Stop()
    {
        if (moving)
        {
            CompositionTarget.Rendering -= Tick;
            moving = false;
        }
        vel = 0;
    }

    /// <summary>glideStep: the exact solution, so it is stable at any frame time.</summary>
    internal static (double Pos, double Vel) Step(double pos, double vel, double target, double dt)
    {
        var d = pos - target;
        var e = Math.Exp(-Omega * dt);
        var j = vel + Omega * d;
        return (target + (d + j * dt) * e, (vel - Omega * j * dt) * e);
    }

    private void Tick(object? sender, object e)
    {
        var now = Stopwatch.GetTimestamp();
        var dt = Math.Min(Math.Max(Stopwatch.GetElapsedTime(last, now).TotalSeconds, 0), 0.05);
        last = now;
        (pos, vel) = Step(pos, vel, target, dt);
        if (Math.Abs(target - pos) < Rest && Math.Abs(vel) < Rest * 8)
        {
            pos = target;
            vel = 0;
            CompositionTarget.Rendering -= Tick;
            moving = false;
        }
        // Whole pixels: a fraction would only shimmer.
        var y = Math.Round(pos);
        if (Math.Abs(y - scroller.VerticalOffset) > 0.01)
        {
            scroller.ChangeView(null, y, null, disableAnimation: true);
        }
    }
}
