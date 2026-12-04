using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using PangeaVPN.Controls;
using PangeaVPN.Core;

namespace PangeaVPN.Views;

/// <summary>The boot screen (#loadingScreen): the brand, a spinner and what the app is waiting on.</summary>
public sealed partial class LoadingView : UserControl
{
    public LoadingView()
    {
        InitializeComponent();
        LoadingBrand.Text = Strings.T("app.brand");
        LoadingBrand.DisplayScript(600);
        LoadingMessage.Text = Strings.T("app.loading.starting");
    }

    public void Show(string message)
    {
        LoadingMessage.Text = message;
        Slide.X = 0;
        LoadingScreen.Opacity = 1;
        Visibility = Visibility.Visible;
    }

    public void SetMessage(string message) => LoadingMessage.Text = message;

    /// <summary>hideLoadingScreen: animateOut, opacity to 0 and 30px toward the start over 250ms ease.</summary>
    public void Hide()
    {
        if (Visibility != Visibility.Visible)
        {
            return;
        }
        Motion.Play(() => Visibility = Visibility.Collapsed,
            Motion.Tween(LoadingScreen, "Opacity", 0, 250, Motion.Ease, from: 1),
            // translateX is physical: toward the left in either direction.
            Motion.Tween(Slide, "X", Strings.IsRtl ? 30 : -30, 250, Motion.Ease, from: 0));
    }
}
