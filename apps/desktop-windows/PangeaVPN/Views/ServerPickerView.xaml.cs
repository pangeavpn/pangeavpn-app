using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Documents;
using Microsoft.UI.Xaml.Media;
using PangeaVPN.Controls;
using PangeaVPN.Core;
using PangeaVPN.Theme;

namespace PangeaVPN.Views;

/// <summary>The full-screen region picker (#serverPickerOverlay).</summary>
public sealed partial class ServerPickerView : UserControl
{
    // The sheet's and the drawer's cubic-bezier(0.32, 0.72, 0, 1).
    private static readonly (double, double, double, double) Glide = (0.32, 0.72, 0, 1);

    private Microsoft.UI.Xaml.Media.Animation.Storyboard? running;
    private readonly PickerRow.Hooks hooks = new();
    private string? rendered;
    private RegionLayout? chrome;

    public ServerPickerView()
    {
        InitializeComponent();
        Chrome(RegionLayout.Tiles);
        hooks.Activated = (row, node) => RegionActivated?.Invoke(row, node);
        hooks.Expand = r => ExpandRequested?.Invoke(r);
        // The chrome's token colours follow the theme.
        ActualThemeChanged += (_, _) =>
        {
            var layout = Layout;
            chrome = null;
            Chrome(layout);
        };
    }

    /// <summary>A region (and a node, when picked from its disclosure) was chosen.</summary>
    public event Action<RegionRow, PickerNode?>? RegionActivated;

    /// <summary>A region's chevron was clicked.</summary>
    public event Action<PickerRegion>? ExpandRequested;

    public bool IsOpen { get; private set; }

    private RegionLayout Layout => chrome ?? RegionLayout.Tiles;

    /// <summary>renderRegionPicker: headings and rows, or the empty notice.</summary>
    public void Render(ServerPickerState state)
    {
        Chrome(state.Layout);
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
        var layout = state.Layout;
        for (var g = 0; g < state.Groups.Count; g++)
        {
            var group = state.Groups[g];
            list.Add(Heading(group.Heading, layout, g == 0));
            list.Add(layout.OwnPicker() ? Group(group, layout, state) : ClassicGroup(group));
        }
    }

    private FrameworkElement ClassicGroup(PickerGroup group)
    {
        var box = new StackPanel { Spacing = 8, Tag = "region-group" };
        foreach (var region in group.Regions)
        {
            box.Children.Add(PickerRow.Build(region, hooks));
        }
        return box;
    }

    /// <summary>.region-group-heading: 0.53rem caps, margin 0 0 8px; 16px above a later heading; restyled by each layout.</summary>
    private static TextBlock Heading(string text, RegionLayout layout, bool first)
    {
        var heading = Ui.Text("", 8.48, 11, "TextMuted", weight: FontWeights.Bold, tag: "region-group-heading");
        var track = 0.15;
        // margin, physical: left, top, right, bottom.
        var margin = (L: 0.0, T: first ? 0.0 : 16, R: 0.0, B: 8.0);
        switch (layout)
        {
            case RegionLayout.Ledger:
                // "# " in the accent, the mono face, 18px above every heading.
                heading.FontFamily = Ui.Mono;
                heading.LineHeight = 10;
                heading.Inlines.Add(new Run { Text = "# ", Foreground = Ui.Accent });
                margin.T = 18;
                break;
            case RegionLayout.Chips:
                heading.TextAlignment = TextAlignment.Center;
                heading.HorizontalAlignment = HorizontalAlignment.Stretch;
                margin.T = 10;
                break;
            case RegionLayout.Sheet:
                heading.FontWeight = FontWeights.SemiBold;
                track = 0.06;
                margin = (14, first ? 0 : 22, 0, 6);
                break;
            case RegionLayout.Drawer:
                margin.L = 10;
                break;
        }
        heading.Inlines.Add(new Run { Text = Strings.Upper(text) });
        heading.Margin = Ui.Phys(margin.L, margin.T, margin.R, margin.B);
        heading.Tracked(track);
        if (layout != RegionLayout.Chips)
        {
            heading.HorizontalAlignment = HorizontalAlignment.Left;
        }
        return heading;
    }

    /// <summary>A layout's .region-group: its container, its rows and wraps, and its column header (ledger).</summary>
    private FrameworkElement Group(PickerGroup group, RegionLayout layout, ServerPickerState state)
    {
        var items = group.Regions.Select(r => RegionPicker.Region(r, layout, hooks)).ToList();
        switch (layout)
        {
            case RegionLayout.Chips:
            {
                var wrap = new WrapPanel { Spacing = 8, Centered = true, StretchLines = true, Tag = "region-group" };
                items.ForEach(wrap.Children.Add);
                return wrap;
            }
            case RegionLayout.Poster:
            {
                var grid = new AutoFillGrid { MinColumn = 240, Spacing = 10, Tag = "region-group" };
                items.ForEach(grid.Children.Add);
                return grid;
            }
            case RegionLayout.Sheet:
            {
                // gap 0, a rounded surface; a hairline over each item after the first,
                // from 56px (50px between two rows: the hero's rule outranks it).
                var stack = new StackPanel();
                for (var i = 0; i < items.Count; i++)
                {
                    if (i == 0)
                    {
                        stack.Children.Add(items[i]);
                        continue;
                    }
                    var cell = new Grid();
                    cell.Children.Add(items[i]);
                    var bothRows = items[i] is RegionRowView && items[i - 1] is RegionRowView;
                    cell.Children.Add(new Border
                    {
                        Height = 1,
                        VerticalAlignment = VerticalAlignment.Top,
                        Margin = Ui.Phys(bothRows ? 50 : 56, 0, 0, 0),
                        IsHitTestVisible = false,
                    }.ThemeBrush(Border.BackgroundProperty, "Border"));
                    stack.Children.Add(cell);
                }
                var box = new Border { Tag = "region-group", CornerRadius = new CornerRadius(14), Child = stack }
                    .ThemeBrush(Border.BackgroundProperty, "BgSurface");
                box.Loaded += (_, _) => PickerRow.ClipRounded(box, 14);
                return box;
            }
            case RegionLayout.Ledger:
            {
                var stack = new StackPanel { Tag = "region-group" };
                stack.Children.Add(LedgerColumns(state.ColumnLocation, state.ColumnLoad));
                items.ForEach(stack.Children.Add);
                return stack;
            }
            default:
            {
                // Drawer: gap 1px.
                var stack = new StackPanel { Spacing = 1, Tag = "region-group" };
                items.ForEach(stack.Children.Add);
                return stack;
            }
        }
    }

    /// <summary>
    /// The ledger's column header: ::before (the location column, a muted
    /// rule under it) and ::after (the load column, at the inline end, 44px
    /// in from the right); 700 0.56rem/1 generic monospace, caps, .12em.
    /// </summary>
    private static FrameworkElement LedgerColumns(string location, string load)
    {
        TextBlock Caption(string text)
        {
            var tb = new TextBlock
            {
                Text = Strings.Upper(text),
                FontSize = 8.96,
                FontWeight = FontWeights.Bold,
                LineHeight = 8.96,
                LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
                TextWrapping = TextWrapping.NoWrap,
            }.GenericMono().WithThemeForeground("TextMuted").Tracked(0.12);
            return tb;
        }
        var left = Caption(location);
        var before = new Border
        {
            Child = left,
            Padding = Ui.Phys(16, 6, 4, 6),
            BorderThickness = new Thickness(0, 0, 0, 1),
        }.ThemeBrush(Border.BorderBrushProperty, "TextMuted");
        var right = Caption(load);
        right.Margin = Ui.Phys(16, 6, 44, 6);
        right.HorizontalAlignment = HorizontalAlignment.Right;
        right.VerticalAlignment = VerticalAlignment.Top;
        var grid = new Grid();
        grid.Children.Add(before);
        grid.Children.Add(right);
        return grid;
    }

    /// <summary>The overlay's frame, header and list padding as the layout restyles them.</summary>
    private void Chrome(RegionLayout layout)
    {
        if (chrome == layout)
        {
            return;
        }
        chrome = layout;
        var header = ServerPickerOverlayHeader;
        var title = ServerPickerOverlayTitle;
        var close = ServerPickerOverlayCloseBtn;

        // The frame: the whole window; the sheet 84% high at the bottom; the drawer 380px at the right.
        OverlayBox.Height = double.NaN;
        OverlayBox.Width = double.NaN;
        OverlayBox.VerticalAlignment = VerticalAlignment.Stretch;
        OverlayBox.HorizontalAlignment = HorizontalAlignment.Stretch;
        ServerPickerOverlay.CornerRadius = new CornerRadius(0);
        ServerPickerOverlay.BorderThickness = new Thickness(0);
        OverlayShadow.Visibility = Visibility.Collapsed;
        switch (layout)
        {
            case RegionLayout.Sheet:
                OverlayBox.VerticalAlignment = VerticalAlignment.Bottom;
                ServerPickerOverlay.CornerRadius = new CornerRadius(22, 22, 0, 0);
                // 0 -10px 40px rgba(0, 0, 0, 0.5)
                OverlayShadow.OffsetY = -10;
                OverlayShadow.Blur = 40;
                OverlayShadow.OffsetX = 0;
                OverlayShadow.ShadowOpacity = 0.5;
                OverlayShadow.ShapeRadius = 22;
                OverlayShadow.Visibility = Visibility.Visible;
                break;
            case RegionLayout.Drawer:
                // left: auto, so the right edge, physically; border-left too.
                OverlayBox.Width = 380;
                OverlayBox.HorizontalAlignment = Strings.IsRtl ? HorizontalAlignment.Left : HorizontalAlignment.Right;
                ServerPickerOverlay.BorderThickness = Ui.Phys(1, 0, 0, 0);
                ServerPickerOverlay.BorderBrush = new SolidColorBrush(ThemeManager.Token("Border"));
                // -20px 0 50px rgba(0, 0, 0, 0.4)
                OverlayShadow.OffsetY = 0;
                OverlayShadow.OffsetX = -20;
                OverlayShadow.Blur = 50;
                OverlayShadow.ShadowOpacity = 0.4;
                OverlayShadow.ShapeRadius = 0;
                OverlayShadow.Visibility = Visibility.Visible;
                break;
        }
        FitSheet();

        // The header.
        header.Padding = new Thickness(24, 20, 24, 20);
        header.BorderThickness = new Thickness(0, 0, 0, 1);
        Grabber.Visibility = Visibility.Collapsed;
        title.FontFamily = Ui.Body;
        title.FontSize = 17.6;
        title.FontWeight = FontWeights.SemiBold;
        title.LineHeight = 23;
        title.CharacterSpacing = 0;
        title.Margin = new Thickness(0);
        title.TextAlignment = TextAlignment.Left;
        title.HorizontalAlignment = HorizontalAlignment.Stretch;
        Grid.SetColumn(title, 0);
        Grid.SetColumnSpan(title, 2);
        var text = Strings.T("serverPicker.title");
        title.Inlines.Clear();
        close.Style = (Style)Application.Current.Resources["OverlayCloseButton"];
        close.ClearValue(WidthProperty);
        close.ClearValue(HeightProperty);
        close.ClearValue(CornerRadiusProperty);
        close.ClearValue(BackgroundProperty);
        close.ClearValue(ForegroundProperty);
        close.Margin = new Thickness(0);
        close.VerticalAlignment = VerticalAlignment.Center;
        close.HorizontalAlignment = HorizontalAlignment.Right;
        Grid.SetColumn(close, 1);
        // .server-picker-overlay-list padding, physical: left, top, right, bottom.
        var list = Ui.Phys(18, 14, 6, 22);
        switch (layout)
        {
            case RegionLayout.Ledger:
                header.Padding = new Thickness(24, 14, 24, 14);
                title.FontFamily = Ui.Mono;
                title.FontSize = 12.8;
                title.LineHeight = 15;
                title.Inlines.Add(new Run { Text = "$ ", Foreground = Ui.Accent });
                text = Strings.Upper(text);
                title.Tracked(0.14);
                // Its border-radius: 4px loses to the generic button rule's 999px.
                close.Width = close.Height = 28;
                close.CornerRadius = new CornerRadius(14);
                list = Ui.Phys(24, 8, 24, 24);
                break;
            case RegionLayout.Chips:
                header.Padding = new Thickness(24, 26, 24, 20);
                header.BorderThickness = new Thickness(0);
                title.FontSize = 22.4;
                title.FontWeight = FontWeights.Bold;
                title.LineHeight = 30;
                title.TextAlignment = TextAlignment.Center;
                // position: absolute; right: 22px; top: 22px, from the overlay's corner.
                close.VerticalAlignment = VerticalAlignment.Top;
                close.HorizontalAlignment = Strings.IsRtl ? HorizontalAlignment.Left : HorizontalAlignment.Right;
                close.Margin = Ui.Phys(0, -4, -2, -10);
                list = Ui.Phys(40, 10, 40, 30);
                break;
            case RegionLayout.Sheet:
                header.Padding = new Thickness(22, 24, 22, 8);
                header.BorderThickness = new Thickness(0);
                Grabber.Visibility = Visibility.Visible;
                title.FontSize = 20.8;
                title.FontWeight = FontWeights.Bold;
                title.LineHeight = 27;
                close.Style = (Style)Application.Current.Resources["OverlayCloseButtonFlat"];
                close.Foreground = new SolidColorBrush(ThemeManager.Token("TextSecondary"));
                list = Ui.Phys(22, 8, 22, 30);
                break;
            case RegionLayout.Poster:
                header.Padding = new Thickness(28, 22, 28, 6);
                header.BorderThickness = new Thickness(0);
                title.FontSize = 27.2;
                // 800: Segoe UI's next heavier face, Black.
                title.FontWeight = FontWeights.Black;
                title.LineHeight = 36;
                if (!Ui.Cursive)
                {
                    title.CharacterSpacing = -30;
                }
                list = Ui.Phys(28, 12, 22, 30);
                break;
            case RegionLayout.Drawer:
                // row-reverse, packed to the start: the close button, then the title.
                header.Padding = new Thickness(18, 16, 18, 16);
                title.FontSize = 15.2;
                title.LineHeight = 20;
                Grid.SetColumn(title, 1);
                Grid.SetColumnSpan(title, 1);
                close.Style = (Style)Application.Current.Resources["OverlayCloseButtonFlat"];
                close.HorizontalAlignment = HorizontalAlignment.Left;
                Grid.SetColumn(close, 0);
                list = Ui.Phys(10, 10, 8, 24);
                break;
        }
        title.Inlines.Add(new Run { Text = text });
        ServerPickerOverlayGroups.Margin = list;
        rendered = null;
    }

    private void FitSheet()
    {
        // height: 84% of the window.
        OverlayBox.Height = Layout == RegionLayout.Sheet && ActualHeight > 0 ? ActualHeight * 0.84 : double.NaN;
    }

    private (double Scrim, double Ms) Shade => Layout switch
    {
        RegionLayout.Sheet => (0.55, 340),
        RegionLayout.Drawer => (0.45, 300),
        _ => (0, 250),
    };

    /// <summary>
    /// .visible: slides in from the inline end and fades in, 250ms ease;
    /// the sheet rises from the bottom over 340ms and the drawer slides in
    /// over 300ms, on the layouts' curve, without the fade, as the scrim
    /// darkens behind them.
    /// </summary>
    public void Open(bool animate = true)
    {
        IsOpen = true;
        Visibility = Visibility.Visible;
        running?.Stop();
        SizeChanged -= OnSized;
        SizeChanged += OnSized;
        FitSheet();
        var (scrim, ms) = Shade;
        if (!animate)
        {
            Slide.X = 0;
            Slide.Y = 0;
            ServerPickerOverlay.Opacity = 1;
            Scrim.Opacity = scrim;
            return;
        }
        Slide.X = 0;
        Slide.Y = 0;
        Scrim.Opacity = 0;
        switch (Layout)
        {
            case RegionLayout.Sheet:
                ServerPickerOverlay.Opacity = 1;
                running = Motion.Play(null,
                    Motion.Tween(Slide, "Y", 0, ms, Glide, from: SheetHeight),
                    Motion.Tween(Scrim, "Opacity", scrim, ms, Motion.Ease, from: 0));
                break;
            case RegionLayout.Drawer:
                ServerPickerOverlay.Opacity = 1;
                // translateX(100%), or -100% under RTL: the mirrored axis makes +width that.
                running = Motion.Play(null,
                    Motion.Tween(Slide, "X", 0, ms, Glide, from: 380),
                    Motion.Tween(Scrim, "Opacity", scrim, ms, Motion.Ease, from: 0));
                break;
            default:
                // Under RTL the mirrored axis makes +width the left edge, as translateX(-100%) is in CSS.
                running = Motion.Play(null,
                    Motion.Tween(Slide, "X", 0, ms, Motion.Ease, from: Width0),
                    Motion.Tween(ServerPickerOverlay, "Opacity", 1, ms, Motion.Ease, from: 0));
                break;
        }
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
        void Done()
        {
            if (!IsOpen)
            {
                Visibility = Visibility.Collapsed;
            }
        }
        var (_, ms) = Shade;
        running = Layout switch
        {
            RegionLayout.Sheet => Motion.Play(Done,
                Motion.Tween(Slide, "Y", SheetHeight, ms, Glide),
                Motion.Tween(Scrim, "Opacity", 0, ms, Motion.Ease)),
            RegionLayout.Drawer => Motion.Play(Done,
                Motion.Tween(Slide, "X", 380, ms, Glide),
                Motion.Tween(Scrim, "Opacity", 0, ms, Motion.Ease)),
            _ => Motion.Play(Done,
                Motion.Tween(Slide, "X", Width0, ms, Motion.Ease),
                Motion.Tween(ServerPickerOverlay, "Opacity", 0, ms, Motion.Ease)),
        };
    }

    private double Width0 => ActualWidth > 0 ? ActualWidth : 640;

    private double SheetHeight => OverlayBox.ActualHeight > 0 ? OverlayBox.ActualHeight : (ActualHeight > 0 ? ActualHeight : 440) * 0.84;

    private void OnSized(object sender, SizeChangedEventArgs e) => FitSheet();
}
