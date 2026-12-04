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

    /// <summary>
    /// Opened, closed and filled by the presenter (.update-overlay.visible):
    /// its buttons only report, a click on the backdrop through <see cref="BackdropClicked"/>.
    /// </summary>
    public bool Driven { get; set; }

    /// <summary>The backdrop was clicked (driven only): a click on the overlay element itself.</summary>
    public event Action? BackdropClicked;

    /// <summary>.visible: shown as it is.</summary>
    public void Open() => Modal.Open(this, Backdrop, ShadowNear, ShadowFar);

    /// <summary>The download (or install) button was pressed.</summary>
    public event Action? DownloadRequested;

    /// <summary>Closed by the button, the backdrop or Escape: the version counts as dismissed.</summary>
    public event Action? Dismissed;

    /// <summary>showUpdateModal: the versions and the button's label (update.download or update.install).</summary>
    public void Show(string current, string latest, string buttonKey = "update.download")
    {
        UpdateCurrentVersion.Text = string.IsNullOrEmpty(current) ? "-" : current;
        UpdateLatestVersion.Text = latest;
        UpdateDownloadBtn.IsEnabled = true;
        UpdateDownloadBtn.Content = Strings.T(buttonKey);
        UpdateMessage.Text = "";
        Modal.Open(this, Backdrop, ShadowNear, ShadowFar);
    }

    /// <summary>The line under the button: progress, verifying, or an error.</summary>
    public void SetMessage(string text) => UpdateMessage.Text = text;

    /// <summary>The button's state while a download runs or after it settles.</summary>
    public void SetButton(string labelKey, bool enabled)
    {
        UpdateDownloadBtn.Content = Strings.T(labelKey);
        UpdateDownloadBtn.IsEnabled = enabled;
    }

    public void Hide() => Modal.Close(this);

    private void OnDownload(object sender, RoutedEventArgs e)
    {
        if (!Driven)
        {
            DownloadRequested?.Invoke();
        }
    }

    private void OnClose(object sender, RoutedEventArgs e)
    {
        if (Driven)
        {
            return;
        }
        Hide();
        Dismissed?.Invoke();
    }

    private void OnBackdropTapped(object sender, TappedRoutedEventArgs e)
    {
        if (Driven)
        {
            BackdropClicked?.Invoke();
            return;
        }
        Hide();
        Dismissed?.Invoke();
    }
}
