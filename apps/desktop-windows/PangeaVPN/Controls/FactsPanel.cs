using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Windows.Foundation;

namespace PangeaVPN.Controls;

/// <summary>
/// .hero-facts: grid-template-columns: repeat(4, minmax(0, auto)). Each
/// column is as wide as its content plus an equal share of what is left, the
/// way CSS grid stretches auto tracks; the transport label is the widest
/// fact and a fixed quarter of the strip would clip it.
/// </summary>
public sealed class FactsPanel : Panel
{
    protected override Size MeasureOverride(Size availableSize)
    {
        double sum = 0, height = 0;
        foreach (var child in Children)
        {
            child.Measure(new Size(double.PositiveInfinity, availableSize.Height));
            sum += child.DesiredSize.Width;
            height = Math.Max(height, child.DesiredSize.Height);
        }
        var width = double.IsInfinity(availableSize.Width) ? sum : availableSize.Width;
        return new Size(width, height);
    }

    protected override Size ArrangeOverride(Size finalSize)
    {
        var visible = Children.Where(c => c.Visibility == Visibility.Visible).ToList();
        var sum = visible.Sum(c => c.DesiredSize.Width);
        var share = visible.Count == 0 ? 0 : (finalSize.Width - sum) / visible.Count;
        double x = 0;
        foreach (var child in visible)
        {
            // minmax(0, auto): a column may shrink below its content, never below zero.
            var w = Math.Max(0, child.DesiredSize.Width + share);
            child.Arrange(new Rect(x, 0, w, finalSize.Height));
            x += w;
        }
        return finalSize;
    }
}
