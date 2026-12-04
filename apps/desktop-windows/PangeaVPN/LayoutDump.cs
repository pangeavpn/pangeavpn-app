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
        // A preview's click=a,b,… runs one click every 700ms first.
        var preview = args.FirstOrDefault(a => a.StartsWith("--preview=", StringComparison.Ordinal) || a.StartsWith("--ui-preview=", StringComparison.Ordinal)) ?? "";
        var click = preview.Split('&').FirstOrDefault(p => p.StartsWith("click=", StringComparison.Ordinal) || p.Contains("preview=click=", StringComparison.Ordinal));
        var clicks = click is null ? 0 : click[(click.IndexOf("click=", StringComparison.Ordinal) + 6)..].Split(',', StringSplitOptions.RemoveEmptyEntries).Length;
        // --dump-delay=<ms> overrides it (screens a timer brings up, like the 30s recovery).
        var delay = args.FirstOrDefault(a => a.StartsWith("--dump-delay=", StringComparison.Ordinal));
        timer.Interval = TimeSpan.FromMilliseconds(delay is not null && int.TryParse(delay["--dump-delay=".Length..], out var ms) ? ms : 2500 + 700 * clicks);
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
                // Both corners: an element whose flow differs from its parent's
                // has its origin on the other side. Under a right-to-left root
                // the points are in the mirrored space; the dump is in the
                // window's (the renderer's) left-to-right pixels.
                var t = fe.TransformToVisual(root);
                var a = t.TransformPoint(new Windows.Foundation.Point(0, 0));
                var b = t.TransformPoint(new Windows.Foundation.Point(fe.ActualWidth, fe.ActualHeight));
                var left = Math.Min(a.X, b.X);
                if (root.FlowDirection == FlowDirection.RightToLeft)
                {
                    left = root.ActualWidth - Math.Max(a.X, b.X);
                }
                boxes.Add(new
                {
                    name = string.IsNullOrEmpty(fe.Name) ? (string)fe.Tag : fe.Name,
                    x = Math.Round(left, 2),
                    y = Math.Round(Math.Min(a.Y, b.Y), 2),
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
