using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Windows.Foundation;

namespace PangeaVPN.Controls;

/// <summary>
/// display: flex; flex-wrap: wrap with one gap both ways: children keep
/// their own size and start a new line when the next would not fit. Under
/// RTL the framework mirrors the arrangement, as CSS flows from the right.
/// </summary>
public sealed class WrapPanel : Panel
{
    public double Spacing { get; set; }

    /// <summary>justify-content: center: each line's leftover room split either side of it.</summary>
    public bool Centered { get; set; }

    /// <summary>align-items: stretch: every child as tall as its line.</summary>
    public bool StretchLines { get; set; }

    /// <summary>flex: 1 1 &lt;basis&gt;: lines break on the basis and the children share what is left; 0 keeps their own widths.</summary>
    public double GrowBasis { get; set; }

    /// <summary>flex-basis: 100%: the child takes a line of its own, as wide as the line (up to its MaxWidth).</summary>
    public static readonly DependencyProperty FullLineProperty =
        DependencyProperty.RegisterAttached("FullLine", typeof(bool), typeof(WrapPanel), new PropertyMetadata(false, (d, _) =>
        {
            if (d is FrameworkElement { Parent: WrapPanel panel })
            {
                panel.InvalidateMeasure();
            }
        }));

    public static void SetFullLine(UIElement el, bool value) => el.SetValue(FullLineProperty, value);

    public static bool GetFullLine(UIElement el) => (bool)el.GetValue(FullLineProperty);

    private readonly record struct Slot(UIElement Child, double Width);

    private readonly record struct Line(List<Slot> Slots, double Width, double Height);

    private List<Line> Lay(double avail, bool measure)
    {
        var lines = new List<Line>();
        var slots = new List<Slot>();
        double x = 0, height = 0;
        void Close()
        {
            if (slots.Count == 0)
            {
                return;
            }
            var width = x - Spacing;
            if (GrowBasis > 0 && !double.IsInfinity(avail))
            {
                // The free room goes to every child alike (flex-grow: 1).
                var share = (avail - width) / slots.Count;
                for (var i = 0; i < slots.Count; i++)
                {
                    slots[i] = slots[i] with { Width = Math.Max(0, slots[i].Width + share) };
                }
                width = avail;
            }
            lines.Add(new Line(slots, width, height));
            slots = [];
            x = 0;
            height = 0;
        }
        foreach (var child in Children)
        {
            if (child.Visibility == Visibility.Collapsed)
            {
                continue;
            }
            var full = GetFullLine(child) && !double.IsInfinity(avail);
            double w;
            if (full)
            {
                var max = child is FrameworkElement fe ? fe.MaxWidth : double.PositiveInfinity;
                w = Math.Min(avail, max);
                if (measure)
                {
                    child.Measure(new Size(w, double.PositiveInfinity));
                }
                Close();
            }
            else if (GrowBasis > 0)
            {
                w = Math.Min(GrowBasis, double.IsInfinity(avail) ? GrowBasis : avail);
                if (measure)
                {
                    child.Measure(new Size(double.IsInfinity(avail) ? w : avail, double.PositiveInfinity));
                }
            }
            else
            {
                if (measure)
                {
                    child.Measure(new Size(avail, double.PositiveInfinity));
                }
                w = child.DesiredSize.Width;
            }
            if (x > 0 && x + w > avail + 0.01)
            {
                Close();
            }
            slots.Add(new Slot(child, w));
            x += w + Spacing;
            height = Math.Max(height, child.DesiredSize.Height);
            if (full)
            {
                Close();
            }
        }
        Close();
        return lines;
    }

    protected override Size MeasureOverride(Size availableSize)
    {
        var lines = Lay(availableSize.Width, true);
        if (GrowBasis > 0)
        {
            // A child is measured at its final width, so its height is right for it.
            foreach (var line in lines)
            {
                foreach (var slot in line.Slots)
                {
                    slot.Child.Measure(new Size(slot.Width, double.PositiveInfinity));
                }
            }
            lines = Lay(availableSize.Width, false);
        }
        var width = lines.Count == 0 ? 0 : lines.Max(l => l.Width);
        var height = lines.Sum(l => l.Height) + Math.Max(0, lines.Count - 1) * Spacing;
        if ((Centered || GrowBasis > 0 || lines.Any(l => l.Slots.Any(s => GetFullLine(s.Child)))) && !double.IsInfinity(availableSize.Width))
        {
            width = availableSize.Width;
        }
        return new Size(double.IsInfinity(availableSize.Width) ? width : Math.Min(width, availableSize.Width), height);
    }

    protected override Size ArrangeOverride(Size finalSize)
    {
        double y = 0;
        foreach (var line in Lay(finalSize.Width, false))
        {
            var x = Centered ? Math.Max(0, (finalSize.Width - line.Width) / 2) : 0;
            foreach (var slot in line.Slots)
            {
                var h = StretchLines ? line.Height : slot.Child.DesiredSize.Height;
                slot.Child.Arrange(new Rect(x, y, slot.Width, h));
                x += slot.Width + Spacing;
            }
            y += line.Height + Spacing;
        }
        return finalSize;
    }
}

/// <summary>
/// display: grid; grid-template-columns: repeat(auto-fill, minmax(min, 1fr))
/// with one gap both ways: as many equal columns as fit, each child a cell
/// as tall as its row; a full-line child (<see cref="WrapPanel.FullLineProperty"/>,
/// grid-column: 1 / -1) a row to itself.
/// </summary>
public sealed class AutoFillGrid : Panel
{
    public double MinColumn { get; set; } = 240;

    public double Spacing { get; set; }

    private (int Count, double Width) Columns(double avail)
    {
        if (double.IsInfinity(avail))
        {
            return (1, MinColumn);
        }
        var n = Math.Max(1, (int)Math.Floor((avail + Spacing) / (MinColumn + Spacing)));
        return (n, Math.Max(0, (avail - Spacing * (n - 1)) / n));
    }

    private IEnumerable<List<(UIElement Child, int Col, int Span)>> Rows(int n)
    {
        var row = new List<(UIElement, int, int)>();
        var col = 0;
        foreach (var child in Children)
        {
            if (child.Visibility == Visibility.Collapsed)
            {
                continue;
            }
            var full = WrapPanel.GetFullLine(child);
            if (col > 0 && (full || col >= n))
            {
                yield return row;
                row = [];
                col = 0;
            }
            row.Add((child, col, full ? n : 1));
            col += full ? n : 1;
        }
        if (row.Count > 0)
        {
            yield return row;
        }
    }

    protected override Size MeasureOverride(Size availableSize)
    {
        var (n, w) = Columns(availableSize.Width);
        double height = 0;
        var rows = 0;
        foreach (var row in Rows(n))
        {
            double h = 0;
            foreach (var (child, _, span) in row)
            {
                child.Measure(new Size(w * span + Spacing * (span - 1), double.PositiveInfinity));
                h = Math.Max(h, child.DesiredSize.Height);
            }
            height += h;
            rows++;
        }
        height += Math.Max(0, rows - 1) * Spacing;
        return new Size(double.IsInfinity(availableSize.Width) ? w : availableSize.Width, height);
    }

    protected override Size ArrangeOverride(Size finalSize)
    {
        var (n, w) = Columns(finalSize.Width);
        double y = 0;
        foreach (var row in Rows(n))
        {
            var h = row.Max(c => c.Child.DesiredSize.Height);
            foreach (var (child, col, span) in row)
            {
                child.Arrange(new Rect(col * (w + Spacing), y, w * span + Spacing * (span - 1), h));
            }
            y += h + Spacing;
        }
        return finalSize;
    }
}
