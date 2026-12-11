using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Animation;
using Microsoft.UI.Xaml.Shapes;
using Windows.Foundation;

namespace PangeaVPN.Controls;

/// <summary>
/// .spinner: a ring in --spinner-track whose top border is --spinner-active.
/// On a round box the coloured top border is the quarter arc between the
/// corner diagonals, cut square. It turns once every 0.85s, linearly.
/// </summary>
public sealed class Spinner : UserControl
{
    public static readonly DependencyProperty ThicknessProperty = DependencyProperty.Register(
        nameof(Thickness), typeof(double), typeof(Spinner), new PropertyMetadata(2.0, (d, _) => ((Spinner)d).Build()));

    /// <summary>The track's colour token; the active arc's token.</summary>
    public string TrackToken { get; set; } = "SpinnerTrack";

    public string ActiveToken { get; set; } = "SpinnerActive";

    /// <summary>A fixed colour for the active arc (the recovery button's spinner uses currentColor).</summary>
    public Brush? ActiveBrush { get; set; }

    public Brush? TrackBrush { get; set; }

    private readonly RotateTransform turn = new();
    private readonly Grid host = new();
    private Storyboard? spin;

    public Spinner()
    {
        IsHitTestVisible = false;
        Width = 14;
        Height = 14;
        host.RenderTransform = turn;
        host.RenderTransformOrigin = new Point(0.5, 0.5);
        Content = host;
        SizeChanged += (_, _) => Build();
        ActualThemeChanged += (_, _) => Build();
        // It turns only while it can be seen: a spinner left turning under
        // a collapsed parent kept the whole window redrawing.
        Motion.WhileSeen(this, seen =>
        {
            spin?.Stop();
            spin = seen ? Motion.Spin(turn, 850) : null;
        });
    }

    public double Thickness
    {
        get => (double)GetValue(ThicknessProperty);
        set => SetValue(ThicknessProperty, value);
    }

    private void Build()
    {
        host.Children.Clear();
        var size = ActualWidth > 0 ? ActualWidth : Width;
        if (double.IsNaN(size) || size <= 0)
        {
            return;
        }
        var t = Thickness;
        var r = (size - t) / 2;
        var c = size / 2;
        host.Children.Add(new Ellipse
        {
            Width = size,
            Height = size,
            StrokeThickness = t,
            Stroke = TrackBrush ?? new SolidColorBrush(Theme.ThemeManager.Token(TrackToken)),
        });
        // From the top-left diagonal (225°) clockwise to the top-right one (315°), y down.
        var a0 = Math.PI * 1.25;
        var a1 = Math.PI * 1.75;
        var figure = new PathFigure { StartPoint = new Point(c + r * Math.Cos(a0), c + r * Math.Sin(a0)) };
        figure.Segments.Add(new ArcSegment
        {
            Point = new Point(c + r * Math.Cos(a1), c + r * Math.Sin(a1)),
            Size = new Size(r, r),
            SweepDirection = SweepDirection.Clockwise,
        });
        var geometry = new PathGeometry();
        geometry.Figures.Add(figure);
        host.Children.Add(new Microsoft.UI.Xaml.Shapes.Path
        {
            Data = geometry,
            StrokeThickness = t,
            Stroke = ActiveBrush ?? new SolidColorBrush(Theme.ThemeManager.Token(ActiveToken)),
        });
    }
}
