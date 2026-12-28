using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Input;
using Microsoft.UI.Xaml.Media;
using Windows.UI;

namespace PangeaVPN.Controls;

/// <summary>
/// #toastContainer: toasts stacked at the top centre (padding 16px, gap 6px),
/// never in the pointer's way. showToast: each is a red pill, green for
/// success or amber for a notice (padding 10px 20px, 0.85rem/500 white, a
/// 0 4px 24px glow of its own colour at 0.28), that drops in over 0.35s, leaves after its time or
/// once the pointer has rested on it for 200ms, and rises out over 0.3s.
/// Its backdrop-filter: blur(10px) is not drawn: at 82% opacity it only
/// softens what shows through.
/// </summary>
public sealed class ToastHost : UserControl
{
    // align-items: center, on the toasts: the column itself spans the window.
    private readonly StackPanel stack = new()
    {
        Spacing = 6,
        Padding = new Thickness(16),
        HorizontalAlignment = HorizontalAlignment.Stretch,
        VerticalAlignment = VerticalAlignment.Top,
    };

    private readonly List<Toast> toasts = [];
    private readonly Dictionary<long, Toast> byNid = [];
    private UIElement? pointerSource;

    public ToastHost()
    {
        IsHitTestVisible = false;
        Content = stack;
        Loaded += (_, _) =>
        {
            // The toasts ignore the pointer, so hit-test its moves over the whole window instead.
            pointerSource = XamlRoot?.Content;
            pointerSource?.AddHandler(PointerMovedEvent, new PointerEventHandler(OnPointerMoved), true);
        };
        Unloaded += (_, _) => pointerSource?.RemoveHandler(PointerMovedEvent, new PointerEventHandler(OnPointerMoved));
    }

    // Shown, dismissed and removed by the presenter (#toastContainer's .toast
    // children, .toast-out on the way out): the host only animates, and
    // reports where each toast is and where the pointer moves, which
    // index.ts hit-tests to dismiss a toast the pointer rests on.

    /// <summary>The pointer moved while toasts show, in the window's content coordinates.</summary>
    public event Action<Windows.Foundation.Point>? PointerMovedOver;

    /// <summary>A toast was laid out: its element's nid and its box.</summary>
    public event Action<long, Windows.Foundation.Rect>? Placed;

    /// <summary>The toasts of #toastContainer: new ones drop in, .toast-out ones rise out, removed ones go.</summary>
    public void Sync(Core.UiNode container)
    {
        var present = new HashSet<long>();
        foreach (var n in container.Elements.Where(e => e.Has("toast")))
        {
            present.Add(n.Nid);
            if (!byNid.TryGetValue(n.Nid, out var toast))
            {
                // What the container's padding leaves a toast (the window is 640 wide until it is laid out).
                var room = (ActualWidth > 0 ? ActualWidth : 640) - stack.Padding.Left - stack.Padding.Right;
                toast = new Toast(this, n.TextContent, n.Has("toast-success"), n.Has("toast-notice"), n.Has("toast-info"), room);
                byNid[n.Nid] = toast;
                toasts.Add(toast);
                stack.Children.Add(toast.Element);
                var nid = n.Nid;
                toast.Element.SizeChanged += (_, _) => Report(nid, toast);
                toast.Enter();
            }
            if (n.Has("toast-out"))
            {
                toast.Dismiss();
            }
        }
        foreach (var (nid, toast) in byNid.ToList())
        {
            if (!present.Contains(nid))
            {
                byNid.Remove(nid);
                Remove(toast);
            }
        }
    }

    private void Report(long nid, Toast toast)
    {
        if (XamlRoot?.Content is UIElement root && toast.Pill.ActualWidth > 0)
        {
            Placed?.Invoke(nid, toast.Pill.TransformToVisual(root).TransformBounds(
                new Windows.Foundation.Rect(0, 0, toast.Pill.ActualWidth, toast.Pill.ActualHeight)));
        }
    }

    private void Remove(Toast toast)
    {
        toasts.Remove(toast);
        stack.Children.Remove(toast.Element);
    }

    private void OnPointerMoved(object sender, PointerRoutedEventArgs e)
    {
        if (toasts.Count == 0 || XamlRoot?.Content is not UIElement root)
        {
            return;
        }
        PointerMovedOver?.Invoke(e.GetCurrentPoint(root).Position);
    }

    private sealed class Toast
    {
        private static readonly Color Red = Color.FromArgb(255, 220, 38, 38);
        private static readonly Color Green = Color.FromArgb(255, 22, 163, 74);
        private static readonly Color Amber = Color.FromArgb(255, 180, 83, 9);
        private static readonly Color Slate = Color.FromArgb(255, 51, 65, 85);

        private readonly ToastHost host;
        private readonly Border pill;
        private readonly TranslateTransform drop = new() { Y = -20 };
        private bool dismissed;

        public Toast(ToastHost host, string message, bool success, bool notice, bool info, double room)
        {
            this.host = host;
            // .toast.toast-notice follows .toast.toast-success in the sheet: 0.9 where they are 0.82,
            // and .toast.toast-info, last, 0.92.
            var color = info ? Slate : notice ? Amber : success ? Green : Red;
            var alpha = (byte)(info ? 235 : notice ? 230 : 209);
            var text = new TextBlock
            {
                Text = message,
                FontFamily = Ui.Body,
                FontSize = 13.6,
                // 500: Chromium draws Segoe UI 500 with the Semibold face.
                FontWeight = Microsoft.UI.Text.FontWeights.SemiBold,
                LineHeight = 18,
                LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
                TextWrapping = TextWrapping.Wrap,
                Foreground = new SolidColorBrush(Color.FromArgb(255, 255, 255, 255)),
            };
            pill = new Border
            {
                Padding = new Thickness(20, 10, 20, 10),
                Background = new SolidColorBrush(Color.FromArgb(alpha, color.R, color.G, color.B)),
                Child = text,
            };
            // border-radius: 999px is half the pill's height.
            pill.SizeChanged += (_, e) => pill.CornerRadius = new CornerRadius(e.NewSize.Height / 2);
            var shadow = new BoxShadow { OffsetY = 4, Blur = 24, ShadowOpacity = 0.28, Tint = color, KnockoutRadius = 19, ShapeRadius = 19 };
            // The glow has the pill's corners: 19 for one line, half its height for more.
            pill.SizeChanged += (_, e) => shadow.ShapeRadius = shadow.KnockoutRadius = e.NewSize.Height / 2;
            // A flex item shrinks to its content, up to the room there is: a
            // message too long for one line is as wide as the container lets
            // it be, where a wrapped TextBlock is only as wide as its longest line.
            text.Measure(new Windows.Foundation.Size(double.PositiveInfinity, double.PositiveInfinity));
            var wraps = text.DesiredSize.Width + pill.Padding.Left + pill.Padding.Right > room;
            Element = new Grid
            {
                Tag = "toast",
                HorizontalAlignment = wraps ? HorizontalAlignment.Stretch : HorizontalAlignment.Center,
                Opacity = 0,
                RenderTransform = drop,
                Children = { shadow, pill },
            };
            Microsoft.UI.Xaml.Automation.AutomationProperties.SetAutomationId(text, "toast");
        }

        public Grid Element { get; }

        public Border Pill => pill;

        /// <summary>toast-in: opacity 0 → 1 and translateY(-20px) → 0, 0.35s ease.</summary>
        public void Enter() => Motion.Play(null,
            Motion.Tween(Element, "Opacity", 1, 350, Motion.Ease, from: 0),
            Motion.Tween(drop, "Y", 0, 350, Motion.Ease, from: -20));

        /// <summary>toast-out: back up and out over 0.3s, then gone.</summary>
        public void Dismiss()
        {
            if (dismissed)
            {
                return;
            }
            dismissed = true;
            Motion.Play(() => host.Remove(this),
                Motion.Tween(Element, "Opacity", 0, 300, Motion.Ease, from: 1),
                Motion.Tween(drop, "Y", -20, 300, Motion.Ease, from: 0));
        }
    }
}
