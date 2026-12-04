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

    public event Action<string>? RemoveRequested;

    public event Action<string, string>? RenameRequested;

    /// <summary>showDevicesModal: the spinner until the list arrives.</summary>
    public void ShowLoading()
    {
        DevicesModalMessage.Text = "";
        DevicesModalItems.Children.Clear();
        DevicesModalItems.Children.Add(LoadingRow());
        Modal.Open(this, Backdrop, ShadowNear, ShadowFar);
    }

    /// <summary>.device-list-loading: a centred spinner, padding 16px 0.</summary>
    internal static FrameworkElement LoadingRow() => new Grid
    {
        Tag = "device-list-loading",
        Padding = new Thickness(0, 16, 0, 16),
        Children = { new Spinner { HorizontalAlignment = HorizontalAlignment.Center } },
    };

    /// <summary>renderDevicesModalList: this device first; none found says so.</summary>
    public void Render(IReadOnlyList<DeviceRow> devices)
    {
        DevicesModalItems.Children.Clear();
        if (devices.Count == 0)
        {
            DevicesModalMessage.Text = Strings.T("devices.none");
            return;
        }
        DevicesModalMessage.Text = "";
        foreach (var d in devices.OrderBy(d => d.IsCurrent ? 0 : 1))
        {
            var item = new DeviceItem(d, inModal: true);
            item.RemoveRequested += id => RemoveRequested?.Invoke(id);
            item.RenameRequested += (id, name) => RenameRequested?.Invoke(id, name);
            DevicesModalItems.Children.Add(item);
        }
    }

    public void SetMessage(string text) => DevicesModalMessage.Text = text;

    public DeviceItem? Item(string id) => DevicesModalItems.Children.OfType<DeviceItem>().FirstOrDefault(i => i.DeviceId == id);

    public void Hide() => Modal.Close(this);

    private void OnClose(object sender, RoutedEventArgs e) => Hide();

    private void OnBackdropTapped(object sender, TappedRoutedEventArgs e) => Hide();
}
