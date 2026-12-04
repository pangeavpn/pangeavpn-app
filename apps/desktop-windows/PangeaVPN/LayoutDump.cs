using System.Text.Json;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Media;

namespace PangeaVPN;

/// <summary>
/// --dump-layout=&lt;file&gt;: writes the box of every named element, in DIPs
/// from the window's client origin, for scripts/parity/compare.mjs to set
/// against the renderer's boxes from scripts/parity/oracle.mjs.
/// </summary>
internal static class LayoutDump
{
    // Held here: a DispatcherQueueTimer whose wrapper is collected stops
    // without firing, and the first GC (the painted layers' bitmaps) would do it.
    private static Microsoft.UI.Dispatching.DispatcherQueueTimer? timer;

    public static void Schedule(Window window, string[] args)
    {
        var arg = args.FirstOrDefault(a => a.StartsWith("--dump-layout=", StringComparison.Ordinal));
        if (arg is null || window.Content is not FrameworkElement root)
        {
            return;
        }
        var file = arg["--dump-layout=".Length..];
        timer = window.DispatcherQueue.CreateTimer();
        timer.Interval = TimeSpan.FromMilliseconds(2500);
        timer.IsRepeating = false;
        timer.Tick += (_, _) =>
        {
            try
            {
                var boxes = new List<object>();
                Walk(root, root, boxes);
                File.WriteAllText(file, JsonSerializer.Serialize(boxes, new JsonSerializerOptions { WriteIndented = true }));
            }
            catch (Exception ex)
            {
                // DispatcherQueue timers drop exceptions silently; say what broke.
                UiLog.Write($"dump-layout: failed {ex}");
            }
            Application.Current.Exit();
        };
        timer.Start();
    }

    private static void Walk(DependencyObject node, FrameworkElement root, List<object> boxes)
    {
        if (node is FrameworkElement fe && fe.Visibility == Visibility.Visible)
        {
            if (!string.IsNullOrEmpty(fe.Name) || fe.Tag is string)
            {
                // The bounds, not the origin: under RightToLeft an element's
                // origin is its right edge, and the root's x runs from the
                // right too, so mirror back to the renderer's left-based x.
                var b = fe.TransformToVisual(root).TransformBounds(new Windows.Foundation.Rect(0, 0, fe.ActualWidth, fe.ActualHeight));
                var x = root.FlowDirection == FlowDirection.RightToLeft ? root.ActualWidth - b.Right : b.X;
                boxes.Add(new
                {
                    name = string.IsNullOrEmpty(fe.Name) ? (string)fe.Tag : fe.Name,
                    x = Math.Round(x, 2),
                    y = Math.Round(b.Y, 2),
                    w = Math.Round(fe.ActualWidth, 2),
                    h = Math.Round(fe.ActualHeight, 2),
                });
            }
            for (var i = 0; i < VisualTreeHelper.GetChildrenCount(node); i++)
            {
                Walk(VisualTreeHelper.GetChild(node, i), root, boxes);
            }
        }
    }
}
