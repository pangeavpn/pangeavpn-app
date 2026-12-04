using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Input;
using PangeaVPN.Controls;
using PangeaVPN.Core;

namespace PangeaVPN.Views;

/// <summary>The update modal (#updateOverlay): versions, the download button and its progress line.</summary>
public sealed partial class UpdateModalView : UserControl
{
    public UpdateModalView()
    {
        InitializeComponent();
        UpdateTitle.Text = Strings.T("update.title");
        UpdateCurrentLabel.Text = Strings.Upper(Strings.T("update.current"));
        UpdateLatestLabel.Text = Strings.Upper(Strings.T("update.latest"));
        UpdateCurrentLabel.Tracked(0.08);
        UpdateLatestLabel.Tracked(0.08);
        UpdateTitle.DisplayScript();
        UpdateCurrentVersion.GenericMono();
        UpdateLatestVersion.GenericMono();
        AutomationProperties.SetName(UpdateCloseBtn, Strings.T("settings.close"));
        AutomationProperties.SetLabeledBy(UpdateOverlay, UpdateTitle);
    }

    // Opened, closed and filled by the presenter (.update-overlay.visible).

    /// <summary>The backdrop was clicked: a click on the overlay element itself.</summary>
    public event Action? BackdropClicked;

    /// <summary>.visible: shown as it is.</summary>
    public void Open() => Modal.Open(this, Backdrop, ShadowNear, ShadowFar);

    public void Hide() => Modal.Close(this);

    private void OnBackdropTapped(object sender, TappedRoutedEventArgs e) => BackdropClicked?.Invoke();
}
