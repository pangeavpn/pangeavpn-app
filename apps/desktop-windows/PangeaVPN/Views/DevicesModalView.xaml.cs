using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Input;
using PangeaVPN.Controls;
using PangeaVPN.Core;

namespace PangeaVPN.Views;

/// <summary>The devices modal (#devicesModal): the account's devices, this one first, with rename and remove.</summary>
public sealed partial class DevicesModalView : UserControl
{
    public DevicesModalView()
    {
        InitializeComponent();
        DevicesModalTitle.Text = Strings.T("devices.title");
        DevicesModalTitle.DisplayScript();
        DevicesModalSubtitle.Text = Strings.T("devices.subtitle");
        AutomationProperties.SetName(DevicesModal, Strings.T("devices.title"));
        AutomationProperties.SetName(DevicesModalCloseBtn, Strings.T("settings.close"));
    }

    // Opened, closed and filled by the presenter (.update-overlay.visible).

    /// <summary>The backdrop was clicked: a click on the overlay element itself.</summary>
    public event Action? BackdropClicked;

    /// <summary>.visible: shown as it is.</summary>
    public void Open() => Modal.Open(this, Backdrop, ShadowNear, ShadowFar);

    /// <summary>.device-list-loading: a centred spinner, padding 16px 0.</summary>
    internal static FrameworkElement LoadingRow() => new Grid
    {
        Tag = "device-list-loading",
        Padding = new Thickness(0, 16, 0, 16),
        Children = { new Spinner { HorizontalAlignment = HorizontalAlignment.Center } },
    };

    private string? rendered;

    /// <summary>#devicesModalList as index.ts left it: the spinner, or the rows.</summary>
    public void Render(UiNode list, UiActions ui)
    {
        var signature = list.Signature();
        if (signature == rendered)
        {
            return;
        }
        rendered = signature;
        DevicesModalItems.Children.Clear();
        foreach (var el in list.Elements)
        {
            if (el.Has("device-list-loading"))
            {
                DevicesModalItems.Children.Add(LoadingRow());
            }
            else if (el.Has("device-item"))
            {
                DevicesModalItems.Children.Add(new DeviceItem(el, ui));
            }
        }
    }

    public void Hide() => Modal.Close(this);

    private void OnBackdropTapped(object sender, TappedRoutedEventArgs e) => BackdropClicked?.Invoke();
}
