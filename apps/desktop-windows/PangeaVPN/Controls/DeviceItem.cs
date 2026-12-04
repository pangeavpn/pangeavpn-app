using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using PangeaVPN.Core;
using PangeaVPN.Views;
using Windows.Foundation;

namespace PangeaVPN.Controls;

/// <summary>
/// .device-item: the name over its "Added …" date, then the row's buttons;
/// padding 10px 14px, a --border hairline, radius 10px, gap 12px. The
/// buttons fall to the generic accent-pill rule (padding 5px 14px,
/// 0.78rem/600, 28px tall). In the devices modal the row has Rename and
/// Remove (Current, disabled, for this device, which also wears the
/// "This device" badge); on the device-limit screen only Remove.
/// </summary>
public sealed class DeviceItem : UserControl
{
    private readonly Border box = new();
    private readonly string id;
    private readonly StackPanel info = new() { Spacing = 2, Tag = "device-info", VerticalAlignment = VerticalAlignment.Center };
    private readonly StackPanel actions = new() { Orientation = Orientation.Horizontal, Spacing = 6, Tag = "device-actions", VerticalAlignment = VerticalAlignment.Center };

    /// <summary>
    /// The row as index.ts built it (buildDevicesModalItem or renderDeviceList),
    /// in whatever state it is: renaming shows the field and Save and Cancel,
    /// a removal in flight its disabled button. Each control stands for its
    /// element.
    /// </summary>
    public DeviceItem(UiNode node, UiActions ui)
    {
        id = node.Attr("data-device-id") ?? "";
        Tag = "device-item";
        box.Padding = new Thickness(14, 10, 14, 10);
        box.BorderThickness = new Thickness(1);
        box.CornerRadius = new CornerRadius(10);
        box.ThemeBrush(Border.BackgroundProperty, "BgSurface").ThemeBrush(Border.BorderBrushProperty, "Border");
        Content = box;

        var nameNode = node.FindClass("device-name");
        var badgeNode = nameNode?.FindClass("device-current-badge");
        var name = badgeNode is null
            ? nameNode?.TextContent ?? ""
            : nameNode!.Elements.FirstOrDefault(n => !n.Has("device-current-badge"))?.TextContent ?? "";
        var nameText = Ui.Text(name, 14.08, 19, "TextPrimary", weight: Microsoft.UI.Text.FontWeights.SemiBold);
        nameText.TextTrimming = TextTrimming.CharacterEllipsis;
        FrameworkElement nameLine;
        if (badgeNode is not null)
        {
            nameLine = new NameWithBadge(nameText, badgeNode.TextContent) { Tag = "device-name" };
        }
        else
        {
            nameText.Tag = "device-name";
            nameLine = nameText;
        }
        nameLine.Visibility = nameNode is { Hidden: true } ? Visibility.Collapsed : Visibility.Visible;
        if (node.FindClass("device-rename-input") is { } input)
        {
            var renameInput = RenameField();
            AutomationProperties.SetAutomationId(renameInput, "device-rename-input-" + id);
            ui.BindField(input, renameInput);
            info.Children.Add(renameInput);
        }
        var date = Ui.Text(node.FindClass("device-date")?.TextContent ?? "", 12, 16, "TextMuted", tag: "device-date");
        date.TextWrapping = TextWrapping.Wrap;
        info.Children.Add(nameLine);
        info.Children.Add(date);

        var grid = new Grid { ColumnSpacing = 12, UseLayoutRounding = false };
        grid.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        grid.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        grid.Children.Add(info);
        FrameworkElement end;
        Button PillFor(UiNode b)
        {
            var cls = b.Classes.FirstOrDefault(c => c.StartsWith("device-", StringComparison.Ordinal)) ?? "";
            var pill = Pill(b.TextContent, cls);
            AutomationProperties.SetAutomationId(pill, $"{cls}-{id}-{b.TextContent}");
            ui.BindButton(b, pill);
            return pill;
        }
        if (node.FindClass("device-actions") is { } row)
        {
            foreach (var b in row.Elements.Where(e => e.Tag == "button"))
            {
                actions.Children.Add(PillFor(b));
            }
            end = actions;
        }
        else
        {
            var remove = node.Elements.FirstOrDefault(e => e.Tag == "button") is { } b ? PillFor(b) : new Button();
            remove.VerticalAlignment = VerticalAlignment.Center;
            end = remove;
        }
        Grid.SetColumn(end, 1);
        grid.Children.Add(end);
        box.Child = grid;
    }

    /// <summary>.device-rename-input: padding 4px 8px, radius 6px, field colours, 0.88rem/600.</summary>
    private static TextBox RenameField()
    {
        var input = new TextBox
        {
            MaxLength = 40,
            Tag = "device-rename-input",
            Style = (Style)Application.Current.Resources["DiagnosticsNoteInput"],
            Padding = new Thickness(8, 0, 8, 0),
            Height = 29,
            CornerRadius = new CornerRadius(6),
            FontSize = 14.08,
            FontWeight = Microsoft.UI.Text.FontWeights.SemiBold,
        };
        input.ThemeBrush(Control.BackgroundProperty, "FieldBg").ThemeBrush(Control.BorderBrushProperty, "FieldBorder");
        AutomationProperties.SetName(input, Strings.T("devices.renameLabel"));
        return input;
    }

    private static Button Pill(string text, string tag) => new()
    {
        Style = (Style)Application.Current.Resources["AccentPillButton"],
        Content = text,
        Tag = tag,
        Height = 28,
        CornerRadius = new CornerRadius(14),
        FontSize = 12.48,
        FontWeight = Microsoft.UI.Text.FontWeights.SemiBold,
    };
}

/// <summary>
/// .device-name with its .device-current-badge: the name, a space, then the
/// badge (inline-block, margin-left 6px, vertical-align: middle, which makes
/// the line 19.48px). When the line overflows, CSS's text-overflow cuts the
/// badge and ends the line with an ellipsis after the space.
/// </summary>
internal sealed class NameWithBadge : Panel
{
    private readonly TextBlock name;
    private readonly TextBlock ellipsis;
    private readonly Border badge;
    private readonly double spaceWidth;

    public NameWithBadge(TextBlock name, string badgeText)
    {
        this.name = name;
        name.TextTrimming = TextTrimming.None;
        ellipsis = Ui.Text(" …", 14.08, 19, "TextPrimary", weight: Microsoft.UI.Text.FontWeights.SemiBold);
        // .device-current-badge: padding 1px 8px, 0.65rem/600 caps, 0.04em, accent on the accent glow.
        var label = new TextBlock
        {
            Text = Strings.Upper(badgeText),
            FontFamily = Ui.Body,
            FontSize = 10.4,
            FontWeight = Microsoft.UI.Text.FontWeights.SemiBold,
            LineHeight = 14,
            LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
            Foreground = Ui.Accent,
        }.Tracked(0.04);
        badge = new Border
        {
            Tag = "device-current-badge",
            Child = label,
            Padding = new Thickness(8, 1, 8, 1),
            CornerRadius = new CornerRadius(8),
            Background = (Brush)Application.Current.Resources["AccentGlow"],
        };
        var space = new TextBlock { Text = "a a", FontFamily = Ui.Body, FontSize = 14.08, FontWeight = Microsoft.UI.Text.FontWeights.SemiBold };
        var aa = new TextBlock { Text = "aa", FontFamily = Ui.Body, FontSize = 14.08, FontWeight = Microsoft.UI.Text.FontWeights.SemiBold };
        space.Measure(new Size(double.PositiveInfinity, double.PositiveInfinity));
        aa.Measure(new Size(double.PositiveInfinity, double.PositiveInfinity));
        spaceWidth = space.DesiredSize.Width - aa.DesiredSize.Width;
        Children.Add(name);
        Children.Add(badge);
        Children.Add(ellipsis);
    }

    private bool Fits(double available) =>
        name.DesiredSize.Width + spaceWidth + 6 + badge.DesiredSize.Width <= available + 0.01;

    protected override Size MeasureOverride(Size availableSize)
    {
        var inf = new Size(double.PositiveInfinity, double.PositiveInfinity);
        name.Measure(inf);
        badge.Measure(inf);
        ellipsis.Measure(inf);
        var full = name.DesiredSize.Width + spaceWidth + 6 + badge.DesiredSize.Width;
        return new Size(Math.Min(full, availableSize.Width), 19.48);
    }

    protected override Size ArrangeOverride(Size finalSize)
    {
        // The badge's middle sits half an x-height (0.5em of Segoe UI) above the baseline at 15px.
        // The badge keeps its place even when cut: Chrome still lays it out
        // past the edge, the clip hides it and the ellipsis stands in.
        var badgeTop = 15 - 0.25 * 14.08 - badge.DesiredSize.Height / 2;
        var fits = Fits(finalSize.Width);
        var nameWidth = fits ? name.DesiredSize.Width
            : Math.Min(name.DesiredSize.Width, Math.Max(0, finalSize.Width - ellipsis.DesiredSize.Width));
        name.Arrange(new Rect(0, 0, nameWidth, 19));
        badge.Arrange(new Rect(name.DesiredSize.Width + spaceWidth + 6, badgeTop, badge.DesiredSize.Width, badge.DesiredSize.Height));
        ellipsis.Arrange(new Rect(fits ? 0 : nameWidth, 0, fits ? 0 : ellipsis.DesiredSize.Width, 19));
        badge.Opacity = fits ? 1 : 0;
        ellipsis.Opacity = fits ? 0 : 1;
        Clip = new RectangleGeometry { Rect = new Rect(0, 0, finalSize.Width, 19.48) };
        return new Size(finalSize.Width, 19.48);
    }
}
