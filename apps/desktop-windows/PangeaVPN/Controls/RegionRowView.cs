using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Hosting;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Shapes;
using PangeaVPN.Core;
using PangeaVPN.Theme;
using Windows.UI;

namespace PangeaVPN.Controls;

/// <summary>
/// The region list's layouts (Settings → Appearance → Region list), as
/// applyRegionStyle sets html[data-region-style]. Tiles restyles the hero
/// alone; classic is the unscoped styles; the rest restyle the hero and
/// the picker (styles.css, "Region list styles").
/// </summary>
public enum RegionLayout { Tiles, Classic, Ledger, Chips, Sheet, Poster, Drawer }

internal static class RegionLayouts
{
    public static RegionLayout Parse(string? style) => style switch
    {
        "classic" => RegionLayout.Classic,
        "ledger" => RegionLayout.Ledger,
        "chips" => RegionLayout.Chips,
        "sheet" => RegionLayout.Sheet,
        "poster" => RegionLayout.Poster,
        "drawer" => RegionLayout.Drawer,
        _ => RegionLayout.Tiles,
    };

    /// <summary>Tiles and classic keep the classic picker (PickerRow).</summary>
    public static bool OwnPicker(this RegionLayout layout) => layout is not (RegionLayout.Tiles or RegionLayout.Classic);

    /// <summary>A CSS string value as the presenter set it on html's style ("\"Your location\"").</summary>
    public static string CssString(string? value)
    {
        var v = value?.Trim() ?? "";
        if (v.Length >= 2 && v[0] == '"' && v[^1] == '"')
        {
            try
            {
                return System.Text.Json.JsonSerializer.Deserialize<string>(v) ?? "";
            }
            catch (System.Text.Json.JsonException)
            {
                return v[1..^1];
            }
        }
        return v;
    }
}

/// <summary>#regionSlots' rows in document order, whatever the layout put them in: tile i is the i-th .region-row.</summary>
internal static class HeroRows
{
    public static List<Button> Of(Panel? slots)
    {
        var rows = new List<Button>();
        void Walk(UIElement el)
        {
            switch (el)
            {
                case RegionTile or RegionRowView:
                    rows.Add((Button)el);
                    break;
                case Panel panel:
                    foreach (var child in panel.Children)
                    {
                        Walk(child);
                    }
                    break;
                case Border { Child: { } child }:
                    Walk(child);
                    break;
            }
        }
        if (slots is not null)
        {
            Walk(slots);
        }
        return rows;
    }
}

/// <summary>Where a .region-row is drawn.</summary>
internal enum RowPlace
{
    /// <summary>#regionSlots, the hero.</summary>
    Hero,
    /// <summary>Directly in a picker .region-group.</summary>
    Picker,
    /// <summary>The .region-head of a picker .region-wrap.</summary>
    Head,
}

/// <summary>How a layout draws .server-picker-overlay-item-load.</summary>
internal enum LoadKind
{
    /// <summary>The bar, then the percentage (the base rule).</summary>
    Bar,
    /// <summary>Ledger: ten 4px cells over the border colour.</summary>
    Segments,
    /// <summary>Chips: a 7px dot in the level's colour, ringed.</summary>
    Dot,
    /// <summary>Sheet, the drawer's picker: the percentage after a 6px dot.</summary>
    PctDot,
    /// <summary>Poster: a big white percentage over a thin bar.</summary>
    Poster,
    /// <summary>The drawer's hero card: the bar over the percentage, centred.</summary>
    Column,
}

/// <summary>One layout's .region-row in one place, in the CSS's numbers.</summary>
internal sealed record RowSpec
{
    /// <summary>padding, physical: left, top, right, bottom.</summary>
    public Thickness Pad { get; init; }
    public double Gap { get; init; } = 8;
    public double Radius { get; init; }
    /// <summary>border-radius while [aria-current] (sheet); below 0 keeps <see cref="Radius"/>.</summary>
    public double CurrentRadius { get; init; } = -1;
    public double BorderWidth { get; init; } = 1;
    public bool BorderBottomOnly { get; init; }
    public double MinHeight { get; init; }
    /// <summary>width: auto (chips): the row is as wide as its content.</summary>
    public bool AutoWidth { get; init; }

    public double FlagW { get; init; } = 25;
    public double FlagH { get; init; } = 18;
    public double FlagRadius { get; init; } = 2.5;
    /// <summary>clip-path: circle(r) at the box's centre; 0 for a rounded rectangle.</summary>
    public double FlagCircle { get; init; }
    public double FlagMarginV { get; init; }
    public double FlagMarginH { get; init; }
    public bool FlagRing { get; init; } = true;

    public bool NameMono { get; init; }
    public double NameSize { get; init; } = 13.12;
    public double NameLine { get; init; } = 17;
    public int NameWeight { get; init; } = 600;
    public bool NameUpper { get; init; }
    public double NameTrack { get; init; }

    public bool ShowSub { get; init; } = true;
    public bool SubMono { get; init; } = true;
    public double SubSize { get; init; } = 10.56;
    public double SubLine { get; init; } = 12;
    public double SubTop { get; init; } = 1;
    public string SubToken { get; init; } = "TextSecondary";
    public double SubTrack { get; init; }
    /// <summary>Ledger: the name and its caption on one baseline, 10px apart, the text growing.</summary>
    public bool Inline { get; init; }

    public LoadKind Load { get; init; } = LoadKind.Bar;
    public double BarW { get; init; } = 42;
    public double BarH { get; init; } = 5;
    public bool PctMono { get; init; }
    public double PctSize { get; init; } = 11.52;
    public double PctLine { get; init; } = 15;
    public int PctWeight { get; init; } = 400;
    public double LoadGap { get; init; } = 6;
    /// <summary>margin-left: auto on the load (all but chips).</summary>
    public bool LoadPushed { get; init; } = true;

    /// <summary>The rule for a layout's row in a place (the drawer's hero card is <see cref="RegionRowView.DrawerCard"/>).</summary>
    public static RowSpec For(RegionLayout layout, RowPlace place)
    {
        var picker = place != RowPlace.Hero;
        var head = place == RowPlace.Head;
        switch (layout)
        {
            case RegionLayout.Ledger:
                // Rows without a chevron reserve its width: padding-right 36px.
                return new RowSpec
                {
                    Pad = picker ? new Thickness(16, 10, head ? 4 : 36, 10) : new Thickness(16, 8, 4, 8),
                    Gap = picker ? 12 : 8,
                    BorderBottomOnly = !head,
                    BorderWidth = head ? 0 : 1,
                    FlagW = 18, FlagH = 13, FlagRadius = 1,
                    NameMono = true, NameSize = picker ? 12.48 : 11.84, NameLine = picker ? 15 : 14, NameUpper = true, NameTrack = 0.06,
                    SubSize = picker ? 10.24 : 9.92, SubLine = picker ? 12 : 11, SubTop = 2, SubToken = "TextMuted",
                    Inline = true,
                    Load = LoadKind.Segments, BarW = 50, BarH = 8, PctMono = true, PctSize = 10.56, PctLine = 12,
                };
            case RegionLayout.Chips:
                return new RowSpec
                {
                    AutoWidth = !head,
                    Pad = picker ? new Thickness(7, 7, head ? 6 : 16, 7) : new Thickness(5, 5, 13, 5),
                    Gap = picker ? 10 : 8,
                    Radius = 999,
                    BorderWidth = head ? 0 : 1,
                    FlagW = picker ? 42 : 36, FlagH = picker ? 29 : 25, FlagCircle = picker ? 14 : 11.5,
                    FlagMarginV = -2, FlagMarginH = -5, FlagRing = false,
                    NameSize = picker ? 14.72 : 12.8, NameLine = picker ? 20 : 17,
                    ShowSub = false,
                    Load = LoadKind.Dot, LoadPushed = false,
                };
            case RegionLayout.Sheet:
                // Picker rows without a chevron reserve its width: padding-right 56px.
                return new RowSpec
                {
                    Pad = picker ? new Thickness(14, 11, place == RowPlace.Picker ? 56 : 16, 11) : new Thickness(12, 9, 14, 9),
                    Gap = 12,
                    CurrentRadius = 14,
                    BorderWidth = 0,
                    FlagW = picker ? 44 : 40, FlagH = picker ? 31 : 28, FlagCircle = picker ? 14.5 : 13,
                    FlagMarginV = -2, FlagMarginH = -6, FlagRing = false,
                    NameSize = 13.76, NameLine = 18, NameWeight = 500,
                    SubMono = false, SubSize = picker ? 11.2 : 10.56, SubLine = picker ? 15 : 14, SubTop = picker ? 3 : 1, SubToken = "TextMuted",
                    Load = LoadKind.PctDot, PctSize = 11.84, PctLine = 16, LoadGap = 5,
                };
            case RegionLayout.Poster:
                // Picker rows reserve the round chevron's room: padding-right 54px.
                return new RowSpec
                {
                    Pad = picker ? new Thickness(18, 20, 54, 20) : new Thickness(16, 12, 16, 12),
                    Gap = picker ? 12 : 8,
                    Radius = 16,
                    MinHeight = picker ? 76 : 54,
                    NameSize = picker ? 18.4 : 16.32, NameLine = picker ? 25 : 22, NameWeight = 800, NameTrack = -0.01,
                    SubSize = 9.6, SubLine = 11, SubTop = picker ? 3 : 1, SubTrack = 0.04,
                    Load = LoadKind.Poster, BarW = 38, BarH = 3, PctSize = 18.4, PctLine = 25, PctWeight = 800, LoadGap = 3,
                };
            case RegionLayout.Drawer:
                // The picker's rows; rows without a chevron reserve its width: padding-right 44px.
                return new RowSpec
                {
                    Pad = new Thickness(10, 9, place == RowPlace.Picker ? 44 : 10, 9),
                    Gap = 12,
                    Radius = 10,
                    BorderWidth = 0,
                    FlagW = 30, FlagH = 21, FlagCircle = 10, FlagRing = false,
                    NameSize = 13.76, NameLine = 18, NameWeight = 500,
                    SubMono = false, SubSize = 9.92, SubLine = 13, SubTop = 3, SubToken = "TextMuted",
                    Load = LoadKind.PctDot, PctSize = 11.52, PctLine = 15, LoadGap = 6,
                };
            default:
                // Classic, in the hero: the unscoped .region-row.
                return new RowSpec { Pad = new Thickness(11, 7, 11, 7), Radius = 11 };
        }
    }
}

/// <summary>
/// A .region-row as one of the layouts draws it (all but tiles' hero,
/// <see cref="RegionTile"/>, and the classic picker, <see cref="PickerRow"/>):
/// the flag, the name over (or beside) its caption, the load or the
/// multihop role, and the entry badge. Hover and the current region are
/// painted as the layout's rules say.
/// </summary>
internal sealed class RegionRowView : AriaButton
{
    private static readonly Color PosterInk = Color.FromArgb(255, 0x0c, 0x0b, 0x0b);
    private static readonly Color PosterEdge = Color.FromArgb(0x14, 255, 255, 255);
    private static readonly Color White = Color.FromArgb(255, 255, 255, 255);

    private readonly RegionLayout layout;
    private readonly RowPlace place;
    private readonly RowSpec spec;
    private readonly Border card = new();
    private readonly Grid layers = new();
    private Rectangle? dash;
    private Border? ring;
    private Border? marker;
    private VectorIcon? flagIcon;
    private FrameworkElement? flagCell;
    private PosterFlag? poster;
    private BoxShadow? glow;
    private BoxShadow? halo;
    private bool hover;

    /// <summary>The wrap this row heads, which paints the current region (sheet, drawer) and hovers with it.</summary>
    public bool InCurrentWrap { get; init; }

    public RegionRow Row { get; }

    private RegionRowView(RegionRow row, RegionLayout layout, RowPlace place, RowSpec spec)
    {
        Row = row;
        this.layout = layout;
        this.place = place;
        this.spec = spec;
        IsEnabled = !row.Disabled;
        Padding = new Thickness(0);
        HorizontalAlignment = spec.AutoWidth ? HorizontalAlignment.Left : HorizontalAlignment.Stretch;
        HorizontalContentAlignment = HorizontalAlignment.Stretch;
        VerticalContentAlignment = VerticalAlignment.Stretch;
        Template = BareTemplate();
        Tag = "region-row";
        UseSystemFocusVisuals = true;
        AutomationProperties.SetAutomationId(this, "region-row-" + row.Key);
        if (row.Disabled)
        {
            // button:disabled 0.4; .region-row.is-entry 0.55.
            Opacity = row.EntryBadge is not null ? 0.55 : 0.4;
        }
        Content = layers;
        PointerEntered += (_, _) => SetHover(true);
        PointerExited += (_, _) => SetHover(false);
        PointerCanceled += (_, _) => SetHover(false);
        ActualThemeChanged += (_, _) => Paint();
    }

    /// <summary>A row of the hero or the picker. multihop: the hero's .region-slots.is-multihop (no load; the role tag).</summary>
    public static RegionRowView Build(RegionRow row, RegionLayout layout, RowPlace place, bool multihop = false, bool inCurrentWrap = false)
    {
        if (layout == RegionLayout.Drawer && place == RowPlace.Hero)
        {
            return DrawerCard(row, multihop);
        }
        var spec = RowSpec.For(layout, place);
        if (multihop && layout == RegionLayout.Drawer)
        {
            spec = spec with { Pad = new Thickness(14, 10, 14, 10) };
        }
        var view = new RegionRowView(row, layout, place, spec) { InCurrentWrap = inCurrentWrap };
        view.Compose(multihop);
        return view;
    }

    private bool Current => Row.Current;

    private double RadiusNow => Current && spec.CurrentRadius >= 0 ? spec.CurrentRadius : spec.Radius;

    private void Compose(bool multihop)
    {
        card.Padding = Ui.Phys(spec.Pad);
        card.MinHeight = spec.MinHeight;
        card.BorderThickness = spec.BorderBottomOnly ? new Thickness(0, 0, 0, spec.BorderWidth) : new Thickness(spec.BorderWidth);
        card.CornerRadius = new CornerRadius(spec.Radius >= 999 ? 0 : RadiusNow);
        if (spec.Radius >= 999)
        {
            // border-radius 999px: half the row's height, whatever it comes to.
            card.SizeChanged += (_, e) => card.CornerRadius = new CornerRadius(e.NewSize.Height / 2);
        }
        card.BackgroundTransition = new BrushTransition { Duration = TimeSpan.FromMilliseconds(140) };

        var content = new Grid { UseLayoutRounding = false };
        var cells = new List<(FrameworkElement El, GridLength Width, double Gap)>();
        if (layout != RegionLayout.Poster)
        {
            flagCell = Flag();
            cells.Add((flagCell, GridLength.Auto, 0));
        }
        var growText = spec.Inline || (Row.Disabled && Row.EntryBadge is not null);
        // gap: between items; poster's text is the first (its flag is the backdrop).
        cells.Add((Text(), growText ? new GridLength(1, GridUnitType.Star) : GridLength.Auto, cells.Count > 0 ? spec.Gap : 0));
        FrameworkElement? load = multihop || Row.Load is not { } info ? null : LoadView(info);
        FrameworkElement? role = Row.Role is { } r ? RoleTag(r) : null;
        var end = load ?? role;
        var free = new Border();
        var pushed = end is not null && (role is not null || spec.LoadPushed) && !growText && !spec.AutoWidth;
        // The role's margin-inline-start: auto follows the direction; the
        // load's margin-left: auto is physical, so under RTL its free room
        // is past it.
        var freeFirst = pushed && (!Strings.IsRtl || load is null);
        if (freeFirst)
        {
            cells.Add((free, new GridLength(1, GridUnitType.Star), 0));
        }
        if (end is not null)
        {
            cells.Add((end, GridLength.Auto, freeFirst ? 0 : spec.Gap));
        }
        if (pushed && !freeFirst)
        {
            cells.Add((free, new GridLength(1, GridUnitType.Star), 0));
        }
        if (!pushed && !growText && !spec.AutoWidth)
        {
            cells.Add((free, new GridLength(1, GridUnitType.Star), 0));
        }
        if (Row.EntryBadge is { } badge)
        {
            var tag = RegionBits.Badge(badge, layout == RegionLayout.Ledger ? 0 : 4);
            tag.Tag = "region-entry-badge";
            // The gap before it, then its margin-left: 8px, which is physical.
            tag.Margin = Strings.IsRtl ? new Thickness(spec.Gap, 0, 8, 0) : new Thickness(spec.Gap + 8, 0, 0, 0);
            cells.Add((tag, GridLength.Auto, 0));
        }
        for (var i = 0; i < cells.Count; i++)
        {
            var (el, width, gap) = cells[i];
            content.ColumnDefinitions.Add(new ColumnDefinition { Width = width });
            Grid.SetColumn(el, i);
            if (gap > 0 && el != free)
            {
                el.Margin = new Thickness(el.Margin.Left + gap, el.Margin.Top, el.Margin.Right, el.Margin.Bottom);
            }
            el.VerticalAlignment = VerticalAlignment.Center;
            content.Children.Add(el);
        }

        if (layout == RegionLayout.Poster)
        {
            ComposePoster(content);
        }
        else
        {
            card.Child = content;
            layers.Children.Add(card);
        }

        if (layout == RegionLayout.Ledger)
        {
            // ::before: a 6px square at left 2px, the accent on the current row.
            marker = new Border
            {
                Width = 6,
                Height = 6,
                CornerRadius = new CornerRadius(1),
                // left: 2px, physical: XAML's Left is the right under RTL.
                Margin = Ui.Phys(2, 0, 0, 0),
                HorizontalAlignment = Strings.IsRtl ? HorizontalAlignment.Right : HorizontalAlignment.Left,
                VerticalAlignment = VerticalAlignment.Center,
                IsHitTestVisible = false,
            };
            layers.Children.Add(marker);
        }
        if (layout is RegionLayout.Sheet or RegionLayout.Drawer && place != RowPlace.Head)
        {
            // box-shadow: inset 0 0 0 1.5px var(--accent), on the current row.
            ring = new Border
            {
                BorderThickness = new Thickness(1.5),
                CornerRadius = new CornerRadius(RadiusNow),
                IsHitTestVisible = false,
                UseLayoutRounding = false,
            };
            layers.Children.Add(ring);
        }
        if (Row.EntrySlot && layout == RegionLayout.Classic)
        {
            // .region-entry-slot { border-style: dashed }: a Border draws only solid lines.
            // The other layouts' border shorthand outranks it and keeps the line solid.
            dash = new Rectangle
            {
                RadiusX = spec.Radius >= 999 ? 0 : spec.Radius,
                RadiusY = spec.Radius >= 999 ? 0 : spec.Radius,
                StrokeThickness = 1,
                StrokeDashArray = [3, 3],
                IsHitTestVisible = false,
            };
            if (spec.Radius >= 999)
            {
                dash.SizeChanged += (_, e) => dash.RadiusX = dash.RadiusY = e.NewSize.Height / 2;
            }
            if (spec.BorderBottomOnly)
            {
                dash.Height = 1;
                dash.VerticalAlignment = VerticalAlignment.Bottom;
            }
            layers.Children.Add(dash);
        }
        Paint();
    }

    // ── Poster ─────────────────────────────────────────────────

    private void ComposePoster(Grid content)
    {
        // box-shadow: 0 0 0 3px accent/0.25, 0 8px 30px accent/0.25 on the current row.
        glow = new BoxShadow { OffsetY = 8, Blur = 30, ShadowOpacity = 0.25, ShapeRadius = 16, UseAccent = true };
        halo = new BoxShadow { Spread = 3, ShadowOpacity = 0.25, ShapeRadius = 16, UseAccent = true };
        layers.Children.Add(glow);
        layers.Children.Add(halo);
        // The flag, blurred and widened past the row, under a dark wash; the
        // card's own background and border over the top of the stack.
        poster = new PosterFlag(Row.FlagSvg, Row.Country, spec.Radius - 1);
        card.Child = content;
        card.Background = null;
        var under = new Border
        {
            CornerRadius = new CornerRadius(spec.Radius),
            Background = new SolidColorBrush(PosterInk),
        };
        layers.Children.Add(under);
        var backdrop = new Border { Margin = new Thickness(1), Child = poster };
        layers.Children.Add(backdrop);
        layers.Children.Add(card);
    }

    // ── Parts ──────────────────────────────────────────────────

    private FrameworkElement Flag()
    {
        var (cell, icon) = FlagOf(Row, spec);
        flagIcon = icon;
        return cell;
    }

    /// <summary>.region-flag: clipped to its radius or circle, with the ring of its box-shadow.</summary>
    private static (FrameworkElement Cell, VectorIcon Icon) FlagOf(RegionRow row, RowSpec spec)
    {
        var flagIcon = new VectorIcon
        {
            Flag = row.FlagSvg is null ? row.Country : null,
            Markup = row.FlagSvg,
            Width = spec.FlagW,
            Height = spec.FlagH,
            FlowDirection = FlowDirection.LeftToRight,
        };
        var frame = new Border { Width = spec.FlagW, Height = spec.FlagH, Child = flagIcon, Tag = "region-flag" };
        if (spec.FlagCircle > 0)
        {
            frame.Loaded += (_, _) => RegionBits.ClipCircle(frame, spec.FlagCircle);
        }
        else
        {
            frame.Loaded += (_, _) => PickerRow.ClipRounded(frame, (float)spec.FlagRadius);
        }
        var cell = new Grid
        {
            Width = spec.FlagW,
            Height = spec.FlagH,
            Margin = new Thickness(spec.FlagMarginH, spec.FlagMarginV, spec.FlagMarginH, spec.FlagMarginV),
        };
        cell.Children.Add(frame);
        if (spec.FlagRing)
        {
            // box-shadow: 0 0 0 1px (the flag's ring), drawn round the clipped flag.
            cell.Children.Add(new Border
            {
                Width = spec.FlagW + 2,
                Height = spec.FlagH + 2,
                Margin = new Thickness(-1),
                CornerRadius = new CornerRadius(spec.FlagRadius + 1),
                BorderThickness = new Thickness(1),
                IsHitTestVisible = false,
            }.ThemeBrush(Border.BorderBrushProperty, "FlagRing"));
        }
        return (cell, flagIcon);
    }

    private FrameworkElement Text()
    {
        var name = new TextBlock
        {
            Tag = "region-name",
            Text = spec.NameUpper ? Strings.Upper(Row.Name) : Row.Name,
            FontFamily = spec.NameMono ? Ui.Mono : Ui.Body,
            FontSize = spec.NameSize,
            FontWeight = RegionBits.Weight(spec.NameWeight),
            LineHeight = spec.NameLine,
            LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
            TextWrapping = TextWrapping.NoWrap,
            TextTrimming = TextTrimming.CharacterEllipsis,
            TextAlignment = Strings.IsRtl ? TextAlignment.Right : TextAlignment.Left,
        };
        if (Math.Abs(spec.NameTrack) > 1e-6 && !Ui.Cursive)
        {
            name.CharacterSpacing = (int)Math.Round(spec.NameTrack * 1000);
        }
        var nameColor = layout switch
        {
            RegionLayout.Poster => (Color?)White,
            RegionLayout.Chips when Current => White,
            RegionLayout.Ledger when Current => ThemeManager.AccentColor,
            _ => null,
        };
        if (Row.Missing)
        {
            name.WithThemeForeground("Warning");
        }
        else if (nameColor is { } c)
        {
            name.Foreground = new SolidColorBrush(c);
        }
        else
        {
            name.WithThemeForeground("TextPrimary");
        }
        if (layout == RegionLayout.Poster)
        {
            // text-shadow: 0 1px 8px rgba(0, 0, 0, 0.6)
            RegionBits.TextShadow(name, 0, 1, 8, 0.6);
        }
        if (!spec.ShowSub)
        {
            return new StackPanel { Tag = "region-text", Children = { name } };
        }
        var sub = new TextBlock
        {
            Tag = "region-sub",
            Text = Row.Sub,
            FontFamily = spec.SubMono ? Ui.Mono : Ui.Body,
            FontSize = spec.SubSize,
            LineHeight = spec.SubLine,
            LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
            TextWrapping = TextWrapping.NoWrap,
            TextTrimming = TextTrimming.CharacterEllipsis,
            TextAlignment = Strings.IsRtl ? TextAlignment.Right : TextAlignment.Left,
        };
        if (Math.Abs(spec.SubTrack) > 1e-6)
        {
            sub.CharacterSpacing = (int)Math.Round(spec.SubTrack * 1000);
        }
        if (layout == RegionLayout.Poster)
        {
            sub.Foreground = new SolidColorBrush(Color.FromArgb(179, 255, 255, 255));
        }
        else
        {
            sub.WithThemeForeground(spec.SubToken);
        }
        if (spec.Inline)
        {
            // flex-direction: row, baseline: the smaller caption sits 2px lower.
            var grid = new Grid { Tag = "region-text", ColumnSpacing = 10 };
            grid.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            grid.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            name.VerticalAlignment = VerticalAlignment.Top;
            sub.VerticalAlignment = VerticalAlignment.Top;
            sub.Margin = new Thickness(0, spec.SubTop, 0, 0);
            sub.HorizontalAlignment = HorizontalAlignment.Left;
            Grid.SetColumn(sub, 1);
            grid.Children.Add(name);
            grid.Children.Add(sub);
            return grid;
        }
        sub.Margin = new Thickness(0, spec.SubTop, 0, 0);
        var text = new StackPanel { Tag = "region-text", UseLayoutRounding = false };
        text.Children.Add(name);
        text.Children.Add(sub);
        if (!(Row.Disabled && Row.EntryBadge is not null))
        {
            text.HorizontalAlignment = HorizontalAlignment.Left;
        }
        return text;
    }

    private FrameworkElement LoadView(LoadInfo load) =>
        RegionBits.Load(load, spec, layout == RegionLayout.Chips && Current);

    private static TextBlock RoleTag(string role)
    {
        // .region-role: 0.5rem/700, letter-spacing .14em, uppercase, muted.
        var tag = new TextBlock
        {
            Tag = "region-role",
            Text = Strings.Upper(role),
            FontFamily = Ui.Body,
            FontSize = 8,
            FontWeight = FontWeights.Bold,
            CharacterSpacing = Ui.Cursive ? 0 : 140,
            Padding = new Thickness(0, 0, Ui.Cursive ? 0 : 1.12, 0),
            LineHeight = 11,
            LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
        }.WithThemeForeground("TextMuted");
        return tag;
    }

    // ── The drawer's hero card ─────────────────────────────────

    /// <summary>
    /// The drawer's hero: one focused location, its flag cropped to a 52px
    /// circle, "Your location" over the name, the load in a column at the
    /// end; under multihop the role tag takes the label's place.
    /// </summary>
    public static RegionRowView DrawerCard(RegionRow row, bool multihop)
    {
        var spec = new RowSpec { Pad = multihop ? new Thickness(14, 10, 14, 10) : new Thickness(16, 14, 16, 14), Radius = 18 };
        var view = new RegionRowView(row, RegionLayout.Drawer, RowPlace.Hero, spec);
        view.ComposeDrawerCard(multihop);
        return view;
    }

    private void ComposeDrawerCard(bool multihop)
    {
        card.Padding = Ui.Phys(spec.Pad);
        card.BorderThickness = new Thickness(1);
        card.CornerRadius = new CornerRadius(18);
        // grid-template-columns: auto 1fr auto, two auto rows 8px apart. The
        // flag and the load span both rows; a XAML Grid would share their
        // height out between the rows, so the rows are a column of their own.
        var grid = new Grid { ColumnSpacing = 14, UseLayoutRounding = false };
        grid.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        grid.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        grid.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        var rows = new StackPanel { Spacing = 8, UseLayoutRounding = false, VerticalAlignment = VerticalAlignment.Center };
        Grid.SetColumn(rows, 1);
        grid.Children.Add(rows);

        // 30:21 box, cropped to a 52px circle so the flag fills it edge to edge.
        var big = RowSpec.For(RegionLayout.Classic, RowPlace.Hero) with
        {
            FlagW = 74, FlagH = 52, FlagCircle = 26, FlagMarginH = -11, FlagRing = false,
        };
        var (flag, icon) = FlagOf(Row, big);
        flagIcon = icon;
        flag.VerticalAlignment = VerticalAlignment.Center;
        grid.Children.Add(flag);

        FrameworkElement? top = null;
        if (Row.Role is { } role)
        {
            // Auto-placed into the empty first row, pushed to its end.
            var tag = RoleTag(role);
            tag.HorizontalAlignment = HorizontalAlignment.Right;
            top = tag;
        }
        else if (!multihop)
        {
            // ::before: content var(--region-current-label), 0.55rem/700, .14em, the accent.
            var label = new TextBlock
            {
                Text = Strings.Upper(CurrentLabel),
                FontFamily = Ui.Body,
                FontSize = 8.8,
                FontWeight = FontWeights.Bold,
                CharacterSpacing = Ui.Cursive ? 0 : 140,
                LineHeight = 11,
                LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
                Foreground = Ui.Accent,
                TextTrimming = TextTrimming.CharacterEllipsis,
                TextAlignment = Strings.IsRtl ? TextAlignment.Right : TextAlignment.Left,
            };
            top = label;
        }
        if (top is not null)
        {
            rows.Children.Add(top);
        }

        var text = new StackPanel { Tag = "region-text", UseLayoutRounding = false };
        var name = Ui.Text(Row.Name, 18.4, 25, Row.Missing ? "Warning" : "TextPrimary", weight: FontWeights.Bold, tag: "region-name");
        name.TextTrimming = TextTrimming.CharacterEllipsis;
        name.TextAlignment = Strings.IsRtl ? TextAlignment.Right : TextAlignment.Left;
        var sub = Ui.Text(Row.Sub, 10.24, 12, "TextSecondary", Ui.Mono, tag: "region-sub");
        sub.Margin = new Thickness(0, 1, 0, 0);
        sub.TextTrimming = TextTrimming.CharacterEllipsis;
        sub.TextAlignment = name.TextAlignment;
        text.Children.Add(name);
        text.Children.Add(sub);
        rows.Children.Add(text);

        if (!multihop && Row.Load is { } load)
        {
            var column = RegionBits.Load(load, new RowSpec { Load = LoadKind.Column }, false);
            Grid.SetColumn(column, 2);
            column.VerticalAlignment = VerticalAlignment.Center;
            grid.Children.Add(column);
        }
        card.Child = grid;
        // background: radial-gradient(120% 140% at 0% 0%, accent/0.16, transparent 60%), var(--bg-surface)
        var wash = new PaintLayer { Paint = DrawerWash };
        var surface = new Border { CornerRadius = new CornerRadius(18) }.ThemeBrush(Border.BackgroundProperty, "BgSurface");
        var washFrame = new Border { CornerRadius = new CornerRadius(18), Child = wash };
        washFrame.Loaded += (_, _) => PickerRow.ClipRounded(washFrame, 18);
        layers.Children.Add(surface);
        layers.Children.Add(washFrame);
        layers.Children.Add(card);
        Paint();
    }

    /// <summary>--region-current-label, as applyRegionStyle set it ("Your location").</summary>
    public static string CurrentLabel { get; set; } = "";

    private static Func<double, double, PaintLayer.Px> DrawerWash(double w, double h)
    {
        // An ellipse of 120% x 140% of the box, centred on its top-left corner.
        var rx = 1.2 * w;
        var ry = 1.4 * h;
        var accent = ThemeManager.AccentColor;
        return (x, y) =>
        {
            var t = Math.Sqrt(x * x / (rx * rx) + y * y / (ry * ry));
            var a = t >= 0.6 ? 0 : 0.16 * (1 - t / 0.6);
            return PaintLayer.Px.Of(accent, a);
        };
    }

    // ── States ─────────────────────────────────────────────────

    private void SetHover(bool on)
    {
        hover = on;
        Paint();
    }

    private Brush Token(string token) => new SolidColorBrush(ThemeManager.Token(token));

    private static Brush Clear => new SolidColorBrush(Color.FromArgb(0, 0, 0, 0));

    private void Paint()
    {
        var over = hover && IsEnabled;
        Brush? background = null;
        Brush border = Clear;
        switch (layout)
        {
            case RegionLayout.Ledger:
                // No card: a hairline under the row; hover lifts it to the surface.
                background = over ? Token("BgSurface") : Clear;
                border = Token("Border");
                if (marker is not null)
                {
                    marker.Background = Current ? Ui.Accent : Clear;
                }
                if (flagIcon is not null)
                {
                    // filter: grayscale(1) contrast(1.1), at 0.75, until hovered or current.
                    var plain = over || Current;
                    if ((flagIcon.ColorFilter is null) != plain)
                    {
                        flagIcon.ColorFilter = plain ? null : ColorFilters.GrayscaleContrast;
                    }
                    flagIcon.Opacity = plain ? 1 : 0.75;
                }
                break;
            case RegionLayout.Chips:
                // The chips' border outranks :hover; the current chip fills with the accent.
                background = place == RowPlace.Head ? Clear : Current ? Ui.Accent : Token("BgSurface");
                border = place == RowPlace.Head ? Clear : Current ? Ui.Accent : Token("Border");
                break;
            case RegionLayout.Sheet:
                background = over ? Token("BgElevated") : Current && !InCurrentWrap && place != RowPlace.Head ? (Brush)Application.Current.Resources["AccentGlow"] : Clear;
                break;
            case RegionLayout.Poster:
                background = null;
                border = Current
                    ? new SolidColorBrush(ThemeManager.WithAlpha(ThemeManager.AccentColor, 0.9))
                    : new SolidColorBrush(PosterEdge);
                if (glow is not null && halo is not null)
                {
                    glow.Visibility = halo.Visibility = Current ? Visibility.Visible : Visibility.Collapsed;
                }
                poster?.SetState(over, Current);
                break;
            case RegionLayout.Drawer when place == RowPlace.Hero:
                // The card keeps its wash; the current one is outlined in the accent.
                border = Current ? Ui.Accent : Token("Border");
                break;
            case RegionLayout.Drawer:
                background = over ? Token("BgSurface") : Current && !InCurrentWrap && place != RowPlace.Head ? (Brush)Application.Current.Resources["AccentGlow"] : Clear;
                break;
            default:
                // Classic: :hover outranks [aria-current] for the border.
                background = Current ? (Brush)Application.Current.Resources["AccentGlow"] : Token("BgSurface");
                border = over ? Token("TextMuted") : Current ? Ui.Accent : Token("BorderSubtle");
                break;
        }
        if (layout != RegionLayout.Poster && !(layout == RegionLayout.Drawer && place == RowPlace.Hero))
        {
            card.Background = background;
        }
        card.BorderBrush = border;
        if (ring is not null)
        {
            ring.BorderBrush = Current && !InCurrentWrap ? Ui.Accent : Clear;
        }
        if (dash is not null)
        {
            dash.Stroke = card.BorderBrush;
            card.BorderBrush = Clear;
        }
    }

    private static ControlTemplate BareTemplate() =>
        (ControlTemplate)Microsoft.UI.Xaml.Markup.XamlReader.Load(
            "<ControlTemplate xmlns='http://schemas.microsoft.com/winfx/2006/xaml/presentation' TargetType='Button'>" +
            "<ContentPresenter Content='{TemplateBinding Content}' HorizontalContentAlignment='Stretch' VerticalContentAlignment='Stretch' AutomationProperties.AccessibilityView='Raw'/>" +
            "</ControlTemplate>");
}
