using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using PangeaVPN.Controls;
using PangeaVPN.Core;

namespace PangeaVPN.Views;

/// <summary>
/// The device-limit screen (#deviceLimitScreen): the account's devices
/// when signing in found no room for this one. Shown, filled and answered
/// by the presenter; its buttons are wired by name.
/// </summary>
public sealed partial class DeviceLimitView : UserControl
{
    private string? rendered;

    public DeviceLimitView()
    {
        InitializeComponent();
        DeviceLimitTitle.DisplayScript();
        DeviceLimitMessage.MinBlockHeight(20);
    }

    /// <summary>The screen as index.ts left it: its shield, and #deviceList's spinner or rows.</summary>
    public void Render(UiNode screen, UiActions ui)
    {
        if (DeviceLimitLogo.Markup is null && screen.FindClass("login-logo")?.Elements.FirstOrDefault() is { } svg)
        {
            DeviceLimitLogo.Markup = svg.SvgMarkup;
        }
        if (ui.Document["deviceList"] is not { } list)
        {
            return;
        }
        var signature = list.Signature();
        if (signature == rendered)
        {
            return;
        }
        rendered = signature;
        DeviceListItems.Children.Clear();
        foreach (var el in list.Elements)
        {
            if (el.Has("device-list-loading"))
            {
                DeviceListItems.Children.Add(DevicesModalView.LoadingRow());
            }
            else if (el.Has("device-item"))
            {
                DeviceListItems.Children.Add(new DeviceItem(el, ui));
            }
        }
    }
}
