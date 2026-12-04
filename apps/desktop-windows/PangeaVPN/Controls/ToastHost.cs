using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Input;
using Microsoft.UI.Xaml.Media;
using Windows.UI;

namespace PangeaVPN.Controls;

/// <summary>
/// #toastContainer: toasts stacked at the top centre (padding 16px, gap 6px),
/// never in the pointer's way. showToast: each is a red pill, or green for
/// success (padding 10px 20px, 0.85rem/500 white, a 0 4px 24px glow of its
/// own colour at 0.28), that drops in over 0.35s, leaves after its time or
/// once the pointer has rested on it for 200ms, and rises out over 0.3s.
/// Its backdrop-filter: blur(10px) is not drawn: at 82% opacity it only
/// softens what shows through.
/// </summary>
public sealed class ToastHost : UserControl
{
    private const double HoverDismissMs = 200;

    private readonly StackPanel stack = new()
    {
        Spacing = 6,
        Padding = new Thickness(16),
        HorizontalAlignment = HorizontalAlignment.Center,
        VerticalAlignment = VerticalAlignment.Top,
    };

    private readonly List<Toast> toasts = [];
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

    /// <summary>showToast(message, durationMs, success).</summary>
    public void Show(string message, int durationMs = 5000, bool success = false)
    {
        var toast = new Toast(this, message, success);
        toasts.Add(toast);
        stack.Children.Add(toast.Element);
        toast.Enter(durationMs);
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
        var at = e.GetCurrentPoint(root).Position;
        foreach (var toast in toasts.ToArray())
        {
            toast.Track(at, root);
        }
    }

    private sealed class Toast
    {
        private static readonly Color Red = Color.FromArgb(255, 220, 38, 38);
        private static readonly Color Green = Color.FromArgb(255, 22, 163, 74);

        private readonly ToastHost host;
        private readonly Border pill;
        private readonly TranslateTransform drop = new() { Y = -20 };
        private readonly Microsoft.UI.Dispatching.DispatcherQueueTimer autoTimer;
        private readonly Microsoft.UI.Dispatching.DispatcherQueueTimer hoverTimer;
        private bool dismissed;

        public Toast(ToastHost host, string message, bool success)
        {
            this.host = host;
            var color = success ? Green : Red;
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
                Background = new SolidColorBrush(Color.FromArgb(209, color.R, color.G, color.B)),
                Child = text,
            };
            // border-radius: 999px is half the pill's height.
            pill.SizeChanged += (_, e) => pill.CornerRadius = new CornerRadius(e.NewSize.Height / 2);
            var shadow = new BoxShadow { OffsetY = 4, Blur = 24, ShadowOpacity = 0.28, Tint = color, KnockoutRadius = 19, ShapeRadius = 19 };
            Element = new Grid
            {
                Tag = "toast",
                HorizontalAlignment = HorizontalAlignment.Center,
                Opacity = 0,
                RenderTransform = drop,
                Children = { shadow, pill },
            };
            autoTimer = host.DispatcherQueue.CreateTimer();
            autoTimer.IsRepeating = false;
            autoTimer.Tick += (_, _) => Dismiss();
            hoverTimer = host.DispatcherQueue.CreateTimer();
            hoverTimer.IsRepeating = false;
            hoverTimer.Interval = TimeSpan.FromMilliseconds(HoverDismissMs);
            hoverTimer.Tick += (_, _) => Dismiss();
        }

        public Grid Element { get; }

        /// <summary>toast-in: opacity 0 → 1 and translateY(-20px) → 0, 0.35s ease.</summary>
        public void Enter(int durationMs)
        {
            Motion.Play(null,
                Motion.Tween(Element, "Opacity", 1, 350, Motion.Ease, from: 0),
                Motion.Tween(drop, "Y", 0, 350, Motion.Ease, from: -20));
            autoTimer.Interval = TimeSpan.FromMilliseconds(durationMs);
            autoTimer.Start();
        }

        public void Track(Windows.Foundation.Point at, UIElement root)
        {
            if (dismissed || pill.ActualWidth <= 0)
            {
                return;
            }
            var box = pill.TransformToVisual(root).TransformBounds(new Windows.Foundation.Rect(0, 0, pill.ActualWidth, pill.ActualHeight));
            if (box.Contains(at))
            {
                if (!hoverTimer.IsRunning)
                {
                    hoverTimer.Start();
                }
                return;
            }
            hoverTimer.Stop();
        }

        /// <summary>toast-out: back up and out over 0.3s, then gone.</summary>
        public void Dismiss()
        {
            if (dismissed)
            {
                return;
            }
            dismissed = true;
            autoTimer.Stop();
            hoverTimer.Stop();
            Motion.Play(() => host.Remove(this),
                Motion.Tween(Element, "Opacity", 0, 300, Motion.Ease, from: 1),
                Motion.Tween(drop, "Y", -20, 300, Motion.Ease, from: 0));
        }
    }
}
