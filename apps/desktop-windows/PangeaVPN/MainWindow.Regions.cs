using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Documents;
using Microsoft.UI.Xaml.Media;
using PangeaVPN.Controls;
using PangeaVPN.Core;
using PangeaVPN.Theme;

namespace PangeaVPN;

/// <summary>
/// The hero's region list as the layout draws it (styles.css, "Region list
/// styles"): its rows, the .region-more door to the picker and the
/// .hero-server-actions row they sit in. Tiles is RenderRegions' own grid.
/// </summary>
public sealed partial class MainWindow
{
    private bool moreHover;
    private bool moreWired;

    /// <summary>#regionSlots for every layout but tiles: the rows in the layout's container.</summary>
    private static FrameworkElement RegionRowsPanel(IReadOnlyList<RegionRow> regions, bool multihop, RegionLayout layout)
    {
        Panel box = layout switch
        {
            // flex-direction: row; flex-wrap: wrap; gap: 6px
            RegionLayout.Chips => new WrapPanel { Spacing = 6 },
            // gap: 0 (ledger, sheet), 7px (the base rule)
            RegionLayout.Ledger or RegionLayout.Sheet => new StackPanel(),
            _ => new StackPanel { Spacing = 7 },
        };
        RegionRowView? previous = null;
        foreach (var row in regions)
        {
            var view = RegionRowView.Build(row, layout, RowPlace.Hero, multihop);
            if (layout == RegionLayout.Drawer && !row.Current && !row.EntrySlot)
            {
                // One focused location: the rest stay in the tree, undrawn.
                view.Visibility = Visibility.Collapsed;
            }
            if (layout == RegionLayout.Sheet && previous is not null)
            {
                // .region-row + .region-row::before: a hairline from 50px over the row.
                var cell = new Grid();
                cell.Children.Add(view);
                cell.Children.Add(new Border
                {
                    Height = 1,
                    VerticalAlignment = VerticalAlignment.Top,
                    Margin = Ui.Phys(50, 0, 0, 0),
                    IsHitTestVisible = false,
                }.ThemeBrush(Border.BackgroundProperty, "Border"));
                box.Children.Add(cell);
            }
            else
            {
                box.Children.Add(view);
            }
            previous = view;
        }
        switch (layout)
        {
            case RegionLayout.Ledger:
                // border-top: 1px solid var(--border)
                return new Border { Child = box, BorderThickness = new Thickness(0, 1, 0, 0) }
                    .ThemeBrush(Border.BorderBrushProperty, "Border");
            case RegionLayout.Sheet:
            {
                // One rounded surface, its rows clipped to it.
                var card = new Border { Child = box, CornerRadius = new CornerRadius(14) }
                    .ThemeBrush(Border.BackgroundProperty, "BgSurface");
                card.Loaded += (_, _) => PickerRow.ClipRounded(card, 14);
                return card;
            }
            default:
                return box;
        }
    }

    /// <summary>The hero's label, the actions row and .region-more as the layout restyles them.</summary>
    private void RestyleRegions(RegionLayout layout)
    {
        // .hero-server-label { display: none } in the drawer.
        HeroServerLabel.Visibility = layout == RegionLayout.Drawer ? Visibility.Collapsed : Visibility.Visible;
        // .hero-server-actions: margin-top 7px; ledger 0, chips 6px, drawer 8px.
        ServerActions.Margin = new Thickness(0, layout switch
        {
            RegionLayout.Ledger => 0,
            RegionLayout.Chips => 6,
            RegionLayout.Drawer => 8,
            _ => 7,
        }, 0, 0);

        var b = ServerPickerBtn;
        if (!moreWired)
        {
            moreWired = true;
            b.PointerEntered += (_, _) => OnMoreHover(true);
            b.PointerExited += (_, _) => OnMoreHover(false);
            b.PointerCanceled += (_, _) => OnMoreHover(false);
            b.ActualThemeChanged += (_, _) => PaintMore();
        }
        // The button's own height: what its padding, border and text come to in the renderer.
        var height = layout switch
        {
            RegionLayout.Tiles => 28,
            RegionLayout.Ledger => 30,
            RegionLayout.Sheet => 39,
            RegionLayout.Poster => 38,
            RegionLayout.Drawer => 34,
            _ => 32,
        };
        b.Height = height;
        ServerActions.Height = Math.Max(30, height);
        RegionMoreDash.Height = height;
        // padding, physical: left, top, right, bottom; the border inside it counts too.
        var (pad, border, radius) = layout switch
        {
            RegionLayout.Tiles => (new Thickness(4, 6, 4, 6), new Thickness(0), 11.0),
            RegionLayout.Ledger => (new Thickness(4, 8, 4, 8), new Thickness(0, 0, 0, 1), 0),
            RegionLayout.Chips => (new Thickness(14, 7, 14, 7), new Thickness(1), height / 2.0),
            RegionLayout.Sheet => (new Thickness(12, 9, 12, 9), new Thickness(0), 14),
            RegionLayout.Poster => (new Thickness(14, 10, 14, 10), new Thickness(1), 16),
            RegionLayout.Drawer => (new Thickness(12, 8, 12, 8), new Thickness(1), 12),
            // Classic: 7px 11px inside the dashed 1px border.
            _ => (new Thickness(11, 7, 11, 7), new Thickness(1), 11),
        };
        b.Padding = Ui.Phys(pad);
        b.BorderThickness = border;
        b.CornerRadius = new CornerRadius(radius);
        RegionMoreDash.RadiusX = RegionMoreDash.RadiusY = radius;
        RegionMoreDash.Visibility = layout == RegionLayout.Classic ? Visibility.Visible : Visibility.Collapsed;

        // The icon shows in classic, tiles and poster; chips packs the row to its start.
        var icon = layout is RegionLayout.Classic or RegionLayout.Tiles or RegionLayout.Poster;
        RegionMoreIcon.Visibility = icon ? Visibility.Visible : Visibility.Collapsed;
        RegionMoreContent.ColumnSpacing = 0;
        RegionMoreContent.ColumnDefinitions[0].Width = new GridLength(icon ? 25 : 0);
        ServerPickerLabel.Margin = new Thickness(icon ? 10 : 0, 0, 0, 0);
        var auto = layout is RegionLayout.Chips or RegionLayout.Drawer;
        RegionMoreContent.ColumnDefinitions[2].Width = auto ? GridLength.Auto : new GridLength(1, GridUnitType.Star);
        RegionMoreContent.HorizontalAlignment = layout == RegionLayout.Drawer ? HorizontalAlignment.Center : HorizontalAlignment.Stretch;
        // gap 10px before the count; its margin-left 6px (drawer) is physical.
        RegionMoreCount.Margin = layout == RegionLayout.Drawer
            ? (Strings.IsRtl ? new Thickness(10, 0, 6, 0) : new Thickness(16, 0, 0, 0))
            : new Thickness(10, 0, 0, 0);
        RegionMoreCount.HorizontalAlignment = auto ? HorizontalAlignment.Left : HorizontalAlignment.Right;
        var chips = layout == RegionLayout.Chips;
        b.HorizontalAlignment = chips ? HorizontalAlignment.Left : HorizontalAlignment.Stretch;
        ServerActions.ColumnDefinitions[0].Width = chips ? GridLength.Auto : new GridLength(1, GridUnitType.Star);
        ServerActions.HorizontalAlignment = chips ? HorizontalAlignment.Left : HorizontalAlignment.Stretch;

        // The label: 0.78rem/600, underlined in tiles; ledger's mono caps; sheet's 0.82rem/500.
        var label = ServerPickerLabel;
        label.FontFamily = Ui.Body;
        label.FontSize = 12.48;
        label.FontWeight = FontWeights.SemiBold;
        label.CharacterSpacing = 0;
        label.TextDecorations = layout == RegionLayout.Tiles ? Windows.UI.Text.TextDecorations.Underline : Windows.UI.Text.TextDecorations.None;
        switch (layout)
        {
            case RegionLayout.Ledger:
                label.FontFamily = Ui.Mono;
                label.FontSize = 10.88;
                if (!Ui.Cursive)
                {
                    label.CharacterSpacing = 80;
                }
                break;
            case RegionLayout.Sheet:
                label.FontSize = 13.12;
                break;
        }
        PaintMore();
    }

    private string? moreLabel;

    /// <summary>The label and count, with what the layout's ::before and ::after add.</summary>
    private void MoreText(RegionLayout layout, string label, string count)
    {
        var key = layout + "\u0001" + label + "\u0001" + count;
        if (key == moreLabel)
        {
            return;
        }
        moreLabel = key;
        ServerPickerLabel.Text = layout == RegionLayout.Ledger ? "→ " + Strings.Upper(label) : label;
        var countBlock = RegionMoreCount;
        countBlock.Inlines.Clear();
        if (layout == RegionLayout.Chips && count.Length > 0)
        {
            // ::before "· " when not :empty
            countBlock.Inlines.Add(new Run { Text = "· " });
        }
        countBlock.Inlines.Add(new Run { Text = count });
        switch (layout)
        {
            case RegionLayout.Sheet:
                // ::after " ›" in the system face at 1rem.
                countBlock.Inlines.Add(new Run { Text = " ›", FontFamily = Ui.Body, FontSize = 16 });
                break;
            case RegionLayout.Drawer:
                countBlock.Inlines.Add(new Run { Text = " →" });
                break;
        }
    }

    private void OnMoreHover(bool on)
    {
        moreHover = on;
        PaintMore();
    }

    /// <summary>.region-more and its :hover, as each layout has them (the text's accent is the style's).</summary>
    private void PaintMore()
    {
        var layout = renderedLayout ?? RegionLayout.Tiles;
        var b = ServerPickerBtn;
        var over = moreHover && b.IsEnabled;
        var clear = new SolidColorBrush(Windows.UI.Color.FromArgb(0, 0, 0, 0));
        Brush Tok(string t) => new SolidColorBrush(ThemeManager.Token(t));
        b.Background = clear;
        b.BorderBrush = clear;
        b.ClearValue(Control.ForegroundProperty);
        switch (layout)
        {
            case RegionLayout.Classic:
                // Dashed var(--border); hovered, solid accent.
                RegionMoreDash.Visibility = over ? Visibility.Collapsed : Visibility.Visible;
                RegionMoreDash.Stroke = Tok("Border");
                b.BorderBrush = over ? Ui.Accent : clear;
                break;
            case RegionLayout.Ledger:
                // The rule stays; hover lifts it to the surface.
                b.BorderBrush = Tok("Border");
                b.Background = over ? Tok("BgSurface") : clear;
                break;
            case RegionLayout.Sheet:
                // A surface card in the accent; no border to light.
                b.Background = Tok("BgSurface");
                b.Foreground = Ui.Accent;
                break;
            case RegionLayout.Chips:
                b.BorderBrush = over ? Ui.Accent : Tok("Border");
                break;
            case RegionLayout.Poster:
            case RegionLayout.Drawer:
                // Their border rule comes after :hover's at the same specificity.
                b.BorderBrush = Tok("Border");
                break;
        }
    }
}
