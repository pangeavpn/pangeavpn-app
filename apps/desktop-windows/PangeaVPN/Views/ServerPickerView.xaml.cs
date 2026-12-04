using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using PangeaVPN.Controls;
using PangeaVPN.Core;

namespace PangeaVPN.Views;

/// <summary>The full-screen region picker (#serverPickerOverlay).</summary>
public sealed partial class ServerPickerView : UserControl
{
    private Microsoft.UI.Xaml.Media.Animation.Storyboard? running;
    private readonly PickerRow.Hooks hooks = new();
    private string? rendered;

    public ServerPickerView()
    {
        InitializeComponent();
        ServerPickerOverlayTitle.Text = Strings.T("serverPicker.title");
        AutomationProperties.SetName(ServerPickerOverlay, Strings.T("serverPicker.title"));
        AutomationProperties.SetName(ServerPickerOverlayCloseBtn, Strings.T("settings.close"));
        AutomationProperties.SetName(ServerPickerOverlayList, Strings.T("serverPicker.serversAriaLabel"));
        // padding: 14px 6px 22px 18px, physical sides.
        ServerPickerOverlayGroups.Margin = Ui.Phys(18, 14, 6, 22);
        hooks.Activated = (row, node) => RegionActivated?.Invoke(row, node);
    }

    /// <summary>
    /// Opened, closed and redrawn by the presenter (#serverPickerOverlay.visible):
    /// the close button and the chevrons only report.
    /// </summary>
    public bool Driven
    {
        get => hooks.Expand is not null;
        set => hooks.Expand = value ? r => ExpandRequested?.Invoke(r) : null;
    }

    /// <summary>A region (and a node, when picked from its disclosure) was chosen.</summary>
    public event Action<RegionRow, PickerNode?>? RegionActivated;

    /// <summary>A region's chevron was clicked (driven only).</summary>
    public event Action<PickerRegion>? ExpandRequested;

    public event Action? Closed;

    public bool IsOpen { get; private set; }

    /// <summary>renderRegionPicker: headings and rows, or the empty notice.</summary>
    public void Render(ServerPickerState state)
    {
        // Rebuilt only when a row changed; a disclosure turns in place.
        var signature = PickerFromDom.Signature(state);
        if (signature == rendered)
        {
            foreach (var (key, open) in PickerFromDom.Expanded(state))
            {
                if (hooks.Expanders.TryGetValue(key, out var turn))
                {
                    turn(open);
                }
            }
            return;
        }
        rendered = signature;
        hooks.Expanders.Clear();
        var list = ServerPickerOverlayGroups.Children;
        list.Clear();
        if (state.Empty is { } empty)
        {
            // .server-picker-overlay-empty: padding 32px 16px, centred, 0.9rem muted.
            list.Add(new TextBlock
            {
                Tag = "server-picker-overlay-empty",
                Text = empty,
                Padding = new Thickness(16, 32, 16, 32),
                TextAlignment = TextAlignment.Center,
                TextWrapping = TextWrapping.Wrap,
                FontFamily = Ui.Body,
                FontSize = 14.4,
                LineHeight = 20,
                LineStackingStrategy = Microsoft.UI.Xaml.LineStackingStrategy.BlockLineHeight,
            }.WithThemeForeground("TextMuted"));
            return;
        }
        for (var g = 0; g < state.Groups.Count; g++)
        {
            var group = state.Groups[g];
            // .region-group-heading: 0.53rem caps, margin 0 0 8px; 16px above a later heading.
            var heading = Ui.Text(Strings.Upper(group.Heading), 8.48, 11, "TextMuted", weight: Microsoft.UI.Text.FontWeights.Bold, tag: "region-group-heading")
                .Tracked(0.15);
            heading.Margin = new Thickness(heading.Margin.Left, g == 0 ? 0 : 16, heading.Margin.Right, 8);
            heading.HorizontalAlignment = HorizontalAlignment.Left;
            list.Add(heading);
            var box = new StackPanel { Spacing = 8, Tag = "region-group" };
            foreach (var region in group.Regions)
            {
                box.Children.Add(PickerRow.Build(region, hooks));
            }
            list.Add(box);
        }
    }

    /// <summary>.visible: slides in from the inline end and fades in, 250ms ease.</summary>
    public void Open(bool animate = true)
    {
        IsOpen = true;
        Visibility = Visibility.Visible;
        running?.Stop();
        if (!animate)
        {
            Slide.X = 0;
            ServerPickerOverlay.Opacity = 1;
            return;
        }
        // Under RTL the mirrored axis makes +width the left edge, as translateX(-100%) is in CSS.
        var width = ActualWidth > 0 ? ActualWidth : 640;
        running = Motion.Play(null,
            Motion.Tween(Slide, "X", 0, 250, Motion.Ease, from: width),
            Motion.Tween(ServerPickerOverlay, "Opacity", 1, 250, Motion.Ease, from: 0));
    }

    public void Close(bool animate = true)
    {
        IsOpen = false;
        running?.Stop();
        if (!animate)
        {
            Visibility = Visibility.Collapsed;
            return;
        }
        var width = ActualWidth > 0 ? ActualWidth : 640;
        running = Motion.Play(() =>
            {
                if (!IsOpen)
                {
                    Visibility = Visibility.Collapsed;
                }
            },
            Motion.Tween(Slide, "X", width, 250, Motion.Ease),
            Motion.Tween(ServerPickerOverlay, "Opacity", 0, 250, Motion.Ease));
    }

    private void OnClose(object sender, RoutedEventArgs e)
    {
        if (Driven)
        {
            return;
        }
        Close();
        Closed?.Invoke();
    }
}
