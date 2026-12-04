using Microsoft.UI.Composition;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Hosting;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Animation;
using PangeaVPN.Core;
using PangeaVPN.Views;

namespace PangeaVPN.Controls;

/// <summary>
/// The picker's region rows: the classic .region-row (flag, name over its
/// caption, the load figure pushed to the end) at the picker's roomier size,
/// and, for a region with several nodes, the .region-wrap that adds the
/// .region-expand chevron and the .region-nodes disclosure.
/// </summary>
internal static class PickerRow
{
    /// <summary>What a list of rows reports, and how a region's disclosure is turned from outside.</summary>
    public sealed class Hooks
    {
        /// <summary>A row (node null) or one of its nodes was clicked.</summary>
        public Action<RegionRow, PickerNode?>? Activated { get; set; }

        /// <summary>The chevron was clicked. Null: the row opens and closes itself.</summary>
        public Action<PickerRegion>? Expand { get; set; }

        /// <summary>Turns a region's disclosure, by its expand key.</summary>
        public Dictionary<string, Action<bool>> Expanders { get; } = [];
    }

    public static FrameworkElement Build(PickerRegion region, Hooks hooks)
    {
        var row = Row(region.Row, region.Nodes.Count >= 2, hooks);
        return region.Nodes.Count < 2 ? row : Wrap(region, row, hooks);
    }

    /// <summary>.region-row: padding 13px 12px, gap 12px, radius 11px.</summary>
    private static Button Row(RegionRow r, bool inWrap, Hooks hooks)
    {
        var button = new Button
        {
            Style = (Style)Application.Current.Resources["CardButton"],
            Padding = new Thickness(12, 13, 12, 13),
            Tag = "region-row",
            IsEnabled = !r.Disabled,
        };
        AutomationProperties.SetName(button, r.Name);
        AutomationProperties.SetAutomationId(button, "region-row-" + r.Key);
        if (inWrap)
        {
            // .region-head .region-row: no border, no background, square.
            button.BorderThickness = new Thickness(0);
            button.Background = new SolidColorBrush(Microsoft.UI.Colors.Transparent);
            button.CornerRadius = new CornerRadius(0);
        }
        else if (r.Current)
        {
            // [aria-current="true"]: the accent outline over the accent glow.
            button.BorderBrush = Ui.Accent;
            button.Background = (Brush)Application.Current.Resources["AccentGlow"];
        }
        if (r.Disabled && r.EntryBadge is not null)
        {
            // .region-row.is-entry: the entry cannot be the exit.
            button.Opacity = 0.55;
        }

        // Flow order: flag, text, then the load with margin-left: auto, which
        // is the start side in LTR and the end side under RTL; the entry badge last.
        var grid = new Grid();
        var cells = new List<(FrameworkElement El, GridLength Width)>
        {
            (Flag(r.Country, 30, 21, 2.5, svg: r.FlagSvg), GridLength.Auto),
            (TextCell(r, r.Disabled && r.EntryBadge is not null), r.Disabled && r.EntryBadge is not null ? new GridLength(1, GridUnitType.Star) : GridLength.Auto),
        };
        var free = (FrameworkElement)new Border();
        if (!Strings.IsRtl)
        {
            cells.Add((free, new GridLength(1, GridUnitType.Star)));
        }
        if (r.Load is { } load)
        {
            cells.Add((LoadIndicator(load), GridLength.Auto));
        }
        if (Strings.IsRtl)
        {
            cells.Add((free, new GridLength(1, GridUnitType.Star)));
        }
        if (r.EntryBadge is { } badge)
        {
            var tag = Badge(badge, 8, 0.11, Ui.Phys(5, 1, 5, 1));
            tag.Tag = "region-entry-badge";
            tag.Margin = Ui.Phys(8, 0, 0, 0);
            cells.Add((tag, GridLength.Auto));
        }
        var gap = false;
        for (var i = 0; i < cells.Count; i++)
        {
            grid.ColumnDefinitions.Add(new ColumnDefinition { Width = cells[i].Width });
            Grid.SetColumn(cells[i].El, i);
            // gap: 12px between flex items; the free space is a margin, not an item.
            if (cells[i].El != free)
            {
                if (gap)
                {
                    var m = cells[i].El.Margin;
                    cells[i].El.Margin = new Thickness(m.Left + 12, m.Top, m.Right, m.Bottom);
                }
                gap = true;
            }
            cells[i].El.VerticalAlignment = VerticalAlignment.Center;
            grid.Children.Add(cells[i].El);
        }
        button.Content = grid;
        button.Click += (_, _) => hooks.Activated?.Invoke(r, null);
        return button;
    }

    private static FrameworkElement TextCell(RegionRow r, bool grow)
    {
        var text = new StackPanel { Tag = "region-text", UseLayoutRounding = false };
        var name = Ui.Text(r.Name, 14.4, 20, "TextPrimary", weight: Microsoft.UI.Text.FontWeights.SemiBold, tag: "region-name");
        name.TextTrimming = TextTrimming.CharacterEllipsis;
        var sub = Ui.Text(r.Sub, 9.92, 11, "TextSecondary", Ui.Mono, tag: "region-sub");
        sub.Margin = new Thickness(0, 3, 0, 0);
        sub.TextTrimming = TextTrimming.CharacterEllipsis;
        text.Children.Add(name);
        text.Children.Add(sub);
        if (!grow)
        {
            text.HorizontalAlignment = HorizontalAlignment.Left;
        }
        return text;
    }

    /// <summary>.region-flag: the flag clipped to its radius, with the 1px ring of its box-shadow.</summary>
    public static FrameworkElement Flag(string country, double w, double h, double radius, string tag = "region-flag", string? svg = null)
    {
        // The presenter's own <svg> wins over the country code.
        var icon = new VectorIcon { Flag = svg is null ? country : null, Markup = svg, Width = w, Height = h };
        var frame = new Border { Width = w, Height = h, Child = icon, Tag = tag };
        frame.Loaded += (_, _) => ClipRounded(frame, (float)radius);
        var ring = new Border
        {
            Width = w + 2,
            Height = h + 2,
            Margin = new Thickness(-1),
            CornerRadius = new CornerRadius(radius + 1),
            BorderThickness = new Thickness(1),
            IsHitTestVisible = false,
        }.ThemeBrush(Border.BorderBrushProperty, "FlagRing");
        var cell = new Grid { Width = w, Height = h };
        cell.Children.Add(frame);
        cell.Children.Add(ring);
        return cell;
    }

    /// <summary>.server-picker-overlay-item-load: a 42x5 bar, gap 6px, the percentage (min-width 30px, right-aligned).</summary>
    public static FrameworkElement LoadIndicator(LoadInfo load)
    {
        var track = new Border
        {
            Tag = "load-bar",
            Width = 42,
            Height = 5,
            CornerRadius = new CornerRadius(3),
            VerticalAlignment = VerticalAlignment.Center,
        }.ThemeBrush(Border.BackgroundProperty, "Border");
        // The fill is a percentage of the bar, from its start (the right under RTL).
        track.Child = new Border
        {
            Width = 42 * load.Pct / 100.0,
            CornerRadius = new CornerRadius(3),
            HorizontalAlignment = HorizontalAlignment.Left,
        }.ThemeBrush(Border.BackgroundProperty, load.Level switch { "high" => "Danger", "mid" => "Warning", _ => "Success" });
        var pct = Ui.Text(load.Label, 11.52, 15, "TextMuted", tag: "load-pct");
        pct.MinWidth = 30;
        pct.TextAlignment = TextAlignment.Right;
        // text-align: right is physical; under RTL XAML would mirror it to the left.
        if (Strings.IsRtl)
        {
            pct.TextAlignment = TextAlignment.Left;
        }
        var panel = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 6, Tag = "server-picker-overlay-item-load" };
        ToolTipService.SetToolTip(panel, load.Title);
        panel.Children.Add(track);
        panel.Children.Add(pct);
        return panel;
    }

    /// <summary>The accent-outlined caps tag of .region-node-badge and .region-entry-badge.</summary>
    private static Border Badge(string text, double size, double tracking, Thickness padding)
    {
        var label = new TextBlock
        {
            Text = Strings.Upper(text),
            FontFamily = Ui.Body,
            FontSize = size,
            FontWeight = Microsoft.UI.Text.FontWeights.Bold,
            LineHeight = 11,
            LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
            Foreground = Ui.Accent,
        }.Tracked(tracking);
        return new Border
        {
            Child = label,
            Padding = padding,
            CornerRadius = new CornerRadius(4),
            BorderThickness = new Thickness(1),
            BorderBrush = Ui.Accent,
            VerticalAlignment = VerticalAlignment.Center,
        };
    }

    /// <summary>.region-wrap: the row and its chevron in .region-head, the nodes below.</summary>
    private static FrameworkElement Wrap(PickerRegion region, Button row, Hooks hooks)
    {
        var current = region.Row.Current;
        var wrap = new Border
        {
            Tag = "region-wrap",
            BorderThickness = new Thickness(1),
            CornerRadius = new CornerRadius(12),
        };
        void Paint(bool hover)
        {
            if (current)
            {
                wrap.Background = (Brush)Application.Current.Resources["AccentGlow"];
            }
            else
            {
                wrap.Background = new SolidColorBrush(Theme.ThemeManager.Token("BgSurface"));
            }
            // .region-wrap:hover outranks [data-current], as for the rows.
            wrap.BorderBrush = hover
                ? new SolidColorBrush(Theme.ThemeManager.Token("TextMutedColor"))
                : current ? Ui.Accent : new SolidColorBrush(Theme.ThemeManager.Token("BorderSubtle"));
        }
        Paint(false);
        wrap.PointerEntered += (_, _) => Paint(true);
        wrap.PointerExited += (_, _) => Paint(false);
        wrap.ActualThemeChanged += (_, _) => Paint(false);

        var head = new Grid { Tag = "region-head" };
        head.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        head.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        head.Children.Add(row);

        var chevron = new VectorIcon { Icon = "disclosureChevron", Width = 15, Height = 15 };
        var rotate = new RotateTransform { Angle = region.Expanded ? 180 : 0 };
        chevron.RenderTransform = rotate;
        chevron.RenderTransformOrigin = new Windows.Foundation.Point(0.5, 0.5);
        var expand = new Button
        {
            Style = (Style)Application.Current.Resources["RegionExpandButton"],
            Content = chevron,
            Tag = "region-expand",
            // border-left is physical: under RTL the chevron sits at the wrap's left edge.
            BorderThickness = Ui.Phys(1, 0, 0, 0),
        };
        AutomationProperties.SetName(expand, Strings.T("region.showServers", "region", region.Row.Name));
        AutomationProperties.SetAutomationId(expand, "region-expand-" + region.Row.Key);
        Grid.SetColumn(expand, 1);
        head.Children.Add(expand);

        // .region-nodes: padding 4px 12px 10px, a hairline above.
        var nodes = new StackPanel
        {
            Tag = "region-nodes",
            Padding = new Thickness(12, 4, 12, 10),
            BorderThickness = new Thickness(0, 1, 0, 0),
            Visibility = region.Expanded ? Visibility.Visible : Visibility.Collapsed,
        }.ThemeBrush(StackPanel.BorderBrushProperty, "BorderSubtle");
        foreach (var node in region.Nodes)
        {
            nodes.Children.Add(NodeRow(region.Row, node, hooks));
        }

        void Turn(bool open)
        {
            if (open == (nodes.Visibility == Visibility.Visible))
            {
                return;
            }
            nodes.Visibility = open ? Visibility.Visible : Visibility.Collapsed;
            // transform 0.2s cubic-bezier(0.32, 0.72, 0, 1)
            var anim = new DoubleAnimationUsingKeyFrames();
            anim.KeyFrames.Add(new SplineDoubleKeyFrame
            {
                KeyTime = TimeSpan.FromMilliseconds(200),
                Value = open ? 180 : 0,
                KeySpline = new KeySpline { ControlPoint1 = new Windows.Foundation.Point(0.32, 0.72), ControlPoint2 = new Windows.Foundation.Point(0, 1) },
            });
            Storyboard.SetTarget(anim, rotate);
            Storyboard.SetTargetProperty(anim, "Angle");
            var sb = new Storyboard();
            sb.Children.Add(anim);
            sb.Begin();
        }
        if (region.ExpandKey is { } expandKey)
        {
            hooks.Expanders[expandKey] = Turn;
        }
        expand.Click += (_, _) =>
        {
            if (hooks.Expand is { } send)
            {
                send(region);
            }
            else
            {
                Turn(nodes.Visibility != Visibility.Visible);
            }
        };

        var stack = new StackPanel();
        stack.Children.Add(head);
        stack.Children.Add(nodes);
        wrap.Child = stack;
        wrap.Loaded += (_, _) => ClipRounded(wrap, 12);
        return wrap;
    }

    /// <summary>.region-node: the node id, its Best/Pinned badge, the load pushed to the end; gap 9px.</summary>
    private static Button NodeRow(RegionRow region, PickerNode node, Hooks hooks)
    {
        var grid = new Grid { ColumnSpacing = 0 };
        var id = new TextBlock
        {
            Text = node.Id,
            Tag = "region-node-id",
            FontFamily = Ui.Mono,
            FontSize = 11.2,
            VerticalAlignment = VerticalAlignment.Center,
        };
        var cells = new List<(FrameworkElement, GridLength)> { (id, GridLength.Auto) };
        if (node.Badge is { } b)
        {
            var badge = Badge(b, 8, 0.11, new Thickness(5, 1, 5, 1));
            badge.Tag = "region-node-badge";
            badge.Margin = new Thickness(9, 0, 0, 0);
            cells.Add((badge, GridLength.Auto));
        }
        var free = new Border();
        if (!Strings.IsRtl)
        {
            cells.Add((free, new GridLength(1, GridUnitType.Star)));
        }
        if (node.Load is { } load)
        {
            var l = LoadIndicator(load);
            l.Margin = new Thickness(9, 0, 0, 0);
            cells.Add((l, GridLength.Auto));
        }
        if (Strings.IsRtl)
        {
            cells.Add((free, new GridLength(1, GridUnitType.Star)));
        }
        for (var i = 0; i < cells.Count; i++)
        {
            grid.ColumnDefinitions.Add(new ColumnDefinition { Width = cells[i].Item2 });
            Grid.SetColumn(cells[i].Item1, i);
            grid.Children.Add(cells[i].Item1);
        }
        var button = new Button
        {
            Style = (Style)Application.Current.Resources["RegionNodeButton"],
            Content = grid,
            Tag = "region-node",
        };
        AutomationProperties.SetName(button, node.Id);
        AutomationProperties.SetAutomationId(button, "region-node-" + node.Id);
        button.Click += (_, _) => hooks.Activated?.Invoke(region, node);
        return button;
    }

    public static void ClipRounded(FrameworkElement el, float radius)
    {
        var visual = ElementCompositionPreview.GetElementVisual(el);
        var compositor = visual.Compositor;
        var geometry = compositor.CreateRoundedRectangleGeometry();
        geometry.Size = new System.Numerics.Vector2((float)el.ActualWidth, (float)el.ActualHeight);
        geometry.CornerRadius = new System.Numerics.Vector2(radius, radius);
        visual.Clip = compositor.CreateGeometricClip(geometry);
        el.SizeChanged += (_, e) => geometry.Size = new System.Numerics.Vector2((float)e.NewSize.Width, (float)e.NewSize.Height);
    }
}
