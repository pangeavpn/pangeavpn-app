using Microsoft.UI.Composition;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Hosting;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Media.Animation;
using PangeaVPN.Core;
using Windows.Foundation;

namespace PangeaVPN.Controls;

/// <summary>One region row as buildRegionRow() makes it: what the shell draws.</summary>
public sealed record RegionRow(
    string Key,
    string Country,
    string Name,
    string Sub,
    bool Current,
    bool Disabled,
    LoadInfo? Load,
    string? EntryBadge)
{
    /// <summary>The flag as the presenter drew it (an &lt;svg&gt; element); wins over <see cref="Country"/>.</summary>
    public string? FlagSvg { get; init; }

    /// <summary>The element's key in the presenter's tree, which a click is sent back to.</summary>
    public string? DomKey { get; init; }

    /// <summary>Multihop's .region-role tag (Entry, Exit), where the load figure sat.</summary>
    public string? Role { get; init; }

    /// <summary>.region-entry-slot: the entry hop, drawn with a dashed border.</summary>
    public bool EntrySlot { get; init; }

    /// <summary>.is-missing: the entry region has no server left; its name turns to the warning colour.</summary>
    public bool Missing { get; init; }

    /// <summary>What the row's element says to a screen reader, where the row is rebuilt when that changes (the picker).</summary>
    public AriaProps A11y { get; init; } = AriaProps.None;
}

/// <summary>buildLoadIndicator(): a clamped, rounded percentage and its level.</summary>
public sealed record LoadInfo(int Pct, string Level, string Label, string Title);

/// <summary>
/// The "tiles" region style (styles.css, 1 · ATLAS TILES): a flag-first
/// card, the load figure pinned top-right, the current region outlined in
/// the accent over a diagonal accent wash.
/// </summary>
public sealed class RegionTile : Button
{
    private readonly Border card = new();
    private readonly TranslateTransform lift = new();
    // .region-entry-slot { border-style: dashed }: a Border draws only solid lines.
    private readonly Microsoft.UI.Xaml.Shapes.Rectangle? dash;

    public RegionTile(RegionRow row)
    {
        Row = row;
        IsEnabled = !row.Disabled;
        Padding = new Thickness(0);
        HorizontalAlignment = HorizontalAlignment.Stretch;
        HorizontalContentAlignment = HorizontalAlignment.Stretch;
        VerticalContentAlignment = VerticalAlignment.Stretch;
        Template = BareTemplate();
        Tag = "region-row";
        AutomationProperties.SetAutomationId(this, "region-tile-" + row.Key);

        // .region-row: padding 12px, radius 14px, surface over a subtle hairline.
        card.Padding = new Thickness(12);
        card.CornerRadius = new CornerRadius(14);
        card.BorderThickness = new Thickness(1);
        if (row.EntrySlot)
        {
            dash = new Microsoft.UI.Xaml.Shapes.Rectangle
            {
                RadiusX = 14,
                RadiusY = 14,
                StrokeThickness = 1,
                StrokeDashArray = [3, 3],
                IsHitTestVisible = false,
            };
        }
        card.BackgroundTransition = new BrushTransition { Duration = TimeSpan.FromMilliseconds(140) };

        var grid = new Grid { RowSpacing = 10 };
        grid.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        grid.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });

        // .region-flag: 38x27, radius 5px, a 1px ring.
        var flag = new VectorIcon { Flag = row.FlagSvg is null ? row.Country : null, Markup = row.FlagSvg, Width = 38, Height = 27, HorizontalAlignment = HorizontalAlignment.Left };
        var flagFrame = new Border
        {
            Tag = "region-flag",
            Width = 38,
            Height = 27,
            HorizontalAlignment = HorizontalAlignment.Left,
            Child = flag,
        };
        flagFrame.Loaded += (_, _) => ClipRounded(flagFrame, 5);
        var ring = new Border
        {
            Width = 40,
            Height = 29,
            Margin = new Thickness(-1),
            HorizontalAlignment = HorizontalAlignment.Left,
            CornerRadius = new CornerRadius(6),
            BorderThickness = new Thickness(1),
            IsHitTestVisible = false,
        };
        ring.BorderBrush = new SolidColorBrush(Theme.ThemeManager.Token("FlagRing"));
        ring.ActualThemeChanged += (_, _) => ring.BorderBrush = new SolidColorBrush(Theme.ThemeManager.Token("FlagRing"));
        var flagCell = new Grid();
        flagCell.Children.Add(flagFrame);
        flagCell.Children.Add(ring);
        grid.Children.Add(flagCell);

        // .region-row: text-align left, which dir=rtl does not mirror.
        var align = Strings.IsRtl ? TextAlignment.Right : TextAlignment.Left;
        var text = new StackPanel { Tag = "region-text" };
        Grid.SetRow(text, 1);
        text.Children.Add(new TextBlock
        {
            Tag = "region-name",
            TextAlignment = align,
            Text = row.Name,
            FontFamily = (FontFamily)Application.Current.Resources["BodyFont"],
            FontSize = 14.72,
            FontWeight = Microsoft.UI.Text.FontWeights.Bold,
            Height = 20,
            LineHeight = 20,
            LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
            TextTrimming = TextTrimming.CharacterEllipsis,
            TextWrapping = TextWrapping.NoWrap,
        }.WithThemeForeground(row.Missing ? "Warning" : "TextPrimary"));
        text.Children.Add(new TextBlock
        {
            Tag = "region-sub",
            TextAlignment = align,
            Text = row.Sub,
            Margin = new Thickness(0, 1, 0, 0),
            FontFamily = (FontFamily)Application.Current.Resources["MonoFont"],
            FontSize = 9.92,
            Opacity = 0.8,
            Height = 11,
            LineHeight = 11,
            LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
            TextTrimming = TextTrimming.CharacterEllipsis,
            TextWrapping = TextWrapping.NoWrap,
        }.WithThemeForeground("TextSecondary"));
        grid.Children.Add(text);

        var layers = new Grid();
        layers.Children.Add(grid);
        if (row.Load is { } load)
        {
            layers.Children.Add(LoadIndicator(load));
        }
        if (row.Role is { } role)
        {
            // .region-role: 0.5rem/700, letter-spacing .14em (after the last
            // letter too), uppercase, muted; top 12px, inset-inline-end 12px.
            var tag = new TextBlock
            {
                Tag = "region-role",
                Text = Strings.Upper(role),
                FontFamily = (FontFamily)Application.Current.Resources["BodyFont"],
                FontSize = 8,
                FontWeight = Microsoft.UI.Text.FontWeights.Bold,
                CharacterSpacing = 140,
                Padding = new Thickness(0, 0, 1.12, 0),
                Height = 11,
                LineHeight = 11,
                LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
                HorizontalAlignment = HorizontalAlignment.Right,
                VerticalAlignment = VerticalAlignment.Top,
            }.WithThemeForeground("TextMuted");
            if (Ui.Cursive)
            {
                tag.CharacterSpacing = 0;
                tag.Padding = new Thickness(0);
            }
            layers.Children.Add(tag);
        }
        if (row.EntryBadge is { } badge)
        {
            layers.Children.Add(new TextBlock
            {
                Text = badge,
                HorizontalAlignment = HorizontalAlignment.Right,
                VerticalAlignment = VerticalAlignment.Top,
                FontSize = 9.92,
                FontWeight = Microsoft.UI.Text.FontWeights.Bold,
            }.WithThemeForeground("TextSecondary"));
        }
        card.Child = layers;
        var shell = new Grid { RenderTransform = lift };
        shell.Children.Add(card);
        if (dash is not null)
        {
            shell.Children.Add(dash);
        }
        Content = shell;

        Paint(hover: false);
        PointerEntered += (_, _) => Paint(hover: true);
        PointerExited += (_, _) => Paint(hover: false);
        ActualThemeChanged += (_, _) => Paint(hover: false);
        Theme.ThemeManager.Changed += () => DispatcherQueue?.TryEnqueue(() => Paint(hover: false));
    }

    public RegionRow Row { get; }

    // A region's <button>: its states (aria-current, aria-expanded on the entry slot) with it.
    protected override Microsoft.UI.Xaml.Automation.Peers.AutomationPeer OnCreateAutomationPeer() => new AriaButtonPeer(this);

    // Tiles' load sits absolutely at top 12px / end 12px: a column of the
    // 34x4 bar over the percentage, aligned to the end, gap 4px.
    private static FrameworkElement LoadIndicator(LoadInfo load)
    {
        var track = new Border
        {
            Tag = "load-bar",
            Width = 34,
            Height = 4,
            CornerRadius = new CornerRadius(3),
            HorizontalAlignment = HorizontalAlignment.Right,
        }.WithThemeBackground("Border");
        var fill = new Border
        {
            Width = 34.0 * load.Pct / 100,
            CornerRadius = new CornerRadius(3),
            HorizontalAlignment = HorizontalAlignment.Left,
        }.WithThemeBackground(load.Level switch { "high" => "Danger", "mid" => "Warning", _ => "Success" });
        track.Child = fill;
        var panel = new StackPanel
        {
            Spacing = 4,
            HorizontalAlignment = HorizontalAlignment.Right,
            VerticalAlignment = VerticalAlignment.Top,
        };
        ToolTipService.SetToolTip(panel, load.Title);
        panel.Children.Add(track);
        panel.Children.Add(new TextBlock
        {
            Tag = "load-pct",
            Text = load.Label,
            FontFamily = (FontFamily)Application.Current.Resources["BodyFont"],
            FontSize = 10.56,
            Height = 14,
            LineHeight = 14,
            LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
            HorizontalAlignment = HorizontalAlignment.Right,
            TextAlignment = TextAlignment.Right,
        }.WithThemeForeground("TextMuted"));
        return panel;
    }

    private void Paint(bool hover)
    {
        if (Row.Current)
        {
            // background: linear-gradient(160deg, accent/0.22, var(--bg-surface) 70%)
            var surface = Theme.ThemeManager.Token("BgSurface");
            var tint = Theme.ThemeManager.WithAlpha(Theme.ThemeManager.AccentColor, 0.22);
            var (start, end) = GradientLine(160, ActualWidth > 0 ? ActualWidth : 156, ActualHeight > 0 ? ActualHeight : 94);
            card.Background = new LinearGradientBrush
            {
                StartPoint = start,
                EndPoint = end,
                GradientStops =
                {
                    // Translucent like the CSS stop: the page shows through.
                    new GradientStop { Color = tint, Offset = 0 },
                    new GradientStop { Color = surface, Offset = 0.7 },
                },
            };
            card.BorderBrush = (Brush)Application.Current.Resources["Accent"];
        }
        else
        {
            card.Background = new SolidColorBrush(Theme.ThemeManager.Token("BgSurface"));
            // .region-row:hover:not(:disabled) { border-color: var(--text-muted); }
            card.BorderBrush = new SolidColorBrush(Theme.ThemeManager.Token(hover && IsEnabled ? "TextMutedColor" : "BorderSubtle"));
        }
        if (dash is not null)
        {
            dash.Stroke = card.BorderBrush;
            card.BorderBrush = new SolidColorBrush(Microsoft.UI.Colors.Transparent);
        }
        // Tiles lift a pixel on hover.
        lift.Y = hover && IsEnabled ? -1 : 0;
    }

    // CSS gradient line for an angle over a w x h box, in relative coordinates.
    private static (Point, Point) GradientLine(double degrees, double w, double h)
    {
        var rad = degrees * Math.PI / 180;
        var dx = Math.Sin(rad);
        var dy = -Math.Cos(rad);
        var len = Math.Abs(w * dx) + Math.Abs(h * dy);
        var cx = w / 2;
        var cy = h / 2;
        var sx = cx - dx * len / 2;
        var sy = cy - dy * len / 2;
        var ex = cx + dx * len / 2;
        var ey = cy + dy * len / 2;
        return (new Point(sx / w, sy / h), new Point(ex / w, ey / h));
    }

    private static void ClipRounded(FrameworkElement el, float radius)
    {
        var visual = ElementCompositionPreview.GetElementVisual(el);
        var compositor = visual.Compositor;
        var geometry = compositor.CreateRoundedRectangleGeometry();
        geometry.Size = new System.Numerics.Vector2((float)el.ActualWidth, (float)el.ActualHeight);
        geometry.CornerRadius = new System.Numerics.Vector2(radius, radius);
        visual.Clip = compositor.CreateGeometricClip(geometry);
    }

    private static ControlTemplate BareTemplate() =>
        (ControlTemplate)Microsoft.UI.Xaml.Markup.XamlReader.Load(
            "<ControlTemplate xmlns='http://schemas.microsoft.com/winfx/2006/xaml/presentation' TargetType='Button'>" +
            "<ContentPresenter x:Name='Presenter' xmlns:x='http://schemas.microsoft.com/winfx/2006/xaml' Content='{TemplateBinding Content}' HorizontalContentAlignment='Stretch' VerticalContentAlignment='Stretch'>" +
            "<VisualStateManager.VisualStateGroups><VisualStateGroup x:Name='CommonStates'>" +
            "<VisualState x:Name='Normal'/><VisualState x:Name='PointerOver'/><VisualState x:Name='Pressed'/>" +
            "<VisualState x:Name='Disabled'><VisualState.Setters><Setter Target='Presenter.Opacity' Value='0.4'/></VisualState.Setters></VisualState>" +
            "</VisualStateGroup></VisualStateManager.VisualStateGroups></ContentPresenter></ControlTemplate>");
}

internal static class ThemeBrushExtensions
{
    /// <summary>Binds a token so it follows the element's theme.</summary>
    public static TextBlock WithThemeForeground(this TextBlock el, string token)
    {
        el.Loaded += (_, _) => el.Foreground = new SolidColorBrush(Theme.ThemeManager.Token(token));
        el.ActualThemeChanged += (_, _) => el.Foreground = new SolidColorBrush(Theme.ThemeManager.Token(token));
        el.Foreground = new SolidColorBrush(Theme.ThemeManager.Token(token));
        return el;
    }

    public static Border WithThemeBackground(this Border el, string token)
    {
        el.Background = new SolidColorBrush(Theme.ThemeManager.Token(token));
        el.ActualThemeChanged += (_, _) => el.Background = new SolidColorBrush(Theme.ThemeManager.Token(token));
        return el;
    }

}
