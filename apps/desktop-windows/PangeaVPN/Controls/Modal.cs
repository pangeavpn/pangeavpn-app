using Microsoft.UI.Xaml;
using PangeaVPN.Theme;

namespace PangeaVPN.Controls;

/// <summary>
/// Showing one of the renderer's .update-overlay modals. Adding .visible
/// switches display from none, so CSS runs no transition: the scrim and the
/// card appear at once and vanish at once. The card carries --card-shadow.
/// </summary>
internal static class Modal
{
    public static void Open(FrameworkElement view, ModalBackdrop backdrop, BoxShadow near, BoxShadow far)
    {
        view.Visibility = Visibility.Visible;
        StyleShadow(near, far);
        if (view.IsLoaded && view.ActualWidth > 0)
        {
            _ = backdrop.CaptureAsync(view);
            return;
        }
        // First shown before the window laid out (a preview): let the page behind paint first.
        void OnLoaded(object s, RoutedEventArgs e)
        {
            view.Loaded -= OnLoaded;
            var timer = view.DispatcherQueue.CreateTimer();
            timer.Interval = TimeSpan.FromMilliseconds(400);
            timer.IsRepeating = false;
            timer.Tick += (_, _) => { _ = backdrop.CaptureAsync(view); Hold.Remove(timer); };
            Hold.Add(timer);
            timer.Start();
        }
        view.Loaded += OnLoaded;
    }

    // A DispatcherQueueTimer whose wrapper is collected never fires.
    private static readonly List<Microsoft.UI.Dispatching.DispatcherQueueTimer> Hold = [];

    public static void Close(FrameworkElement view) => view.Visibility = Visibility.Collapsed;

    /// <summary>--card-shadow: 0 1px 3px black/.12, 0 8px 32px black/.24; light .04 and rgb(26,26,26)/.06.</summary>
    public static void StyleShadow(BoxShadow near, BoxShadow far)
    {
        near.UseAccent = false;
        far.UseAccent = false;
        near.OffsetY = 1;
        near.Blur = 3;
        far.OffsetY = 8;
        far.Blur = 32;
        near.ShadowOpacity = ThemeManager.IsLight ? 0.04 : 0.12;
        far.ShadowOpacity = ThemeManager.IsLight ? 0.06 : 0.24;
    }
}
