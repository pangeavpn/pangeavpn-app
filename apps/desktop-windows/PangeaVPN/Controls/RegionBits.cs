using System.Numerics;
using Microsoft.UI.Composition;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Hosting;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Shapes;
using PangeaVPN.Core;
using PangeaVPN.Theme;
using Windows.UI;

namespace PangeaVPN.Controls;

/// <summary>The pieces the region layouts share: the load as each draws it, badges, clips.</summary>
internal static class RegionBits
{
    public static Windows.UI.Text.FontWeight Weight(int css) => css switch
    {
        // Segoe UI has no 800: Chromium takes the next heavier face, Black.
        >= 800 => FontWeights.Black,
        >= 700 => FontWeights.Bold,
        // Chromium draws Segoe UI's 500 with its Semibold face, as the shell does elsewhere.
        >= 500 => FontWeights.SemiBold,
        _ => FontWeights.Normal,
    };

    private static string LevelToken(string level) => level switch { "high" => "Danger", "mid" => "Warning", _ => "Success" };

    /// <summary>
    /// .server-picker-overlay-item-load as the layout draws it. onAccent: a
    /// chip filled with the accent, whose dot is ringed in white.
    /// </summary>
    public static FrameworkElement Load(LoadInfo load, RowSpec spec, bool onAccent, bool inNode = false)
    {
        FrameworkElement el = spec.Load switch
        {
            LoadKind.Segments => Segments(load, spec, inNode),
            LoadKind.Dot => Dot(load, onAccent),
            LoadKind.PctDot => PctDot(load, spec),
            LoadKind.Poster => inNode ? PosterNodeLoad(load) : PosterLoad(load),
            LoadKind.Column => Column(load),
            _ => BarAndPct(load, spec),
        };
        el.Tag = "server-picker-overlay-item-load";
        ToolTipService.SetToolTip(el, load.Title);
        return el;
    }

    private static Border Bar(LoadInfo load, double w, double h, Color? track = null)
    {
        var bar = new Border
        {
            Tag = "load-bar",
            Width = w,
            Height = h,
            CornerRadius = new CornerRadius(Math.Min(3, h / 2)),
            VerticalAlignment = VerticalAlignment.Center,
        };
        if (track is { } t)
        {
            bar.Background = new SolidColorBrush(t);
        }
        else
        {
            bar.ThemeBrush(Border.BackgroundProperty, "Border");
        }
        bar.Child = new Border
        {
            Width = w * load.Pct / 100,
            CornerRadius = bar.CornerRadius,
            HorizontalAlignment = HorizontalAlignment.Left,
        }.ThemeBrush(Border.BackgroundProperty, LevelToken(load.Level));
        return bar;
    }

    private static TextBlock Pct(LoadInfo load, double size, double line, FontFamily? font = null, int weight = 400, string token = "TextMuted")
    {
        var pct = Ui.Text(load.Label, size, line, token, font, weight == 400 ? null : Weight(weight), "load-pct");
        pct.MinWidth = 30;
        // text-align: right is physical; under RTL XAML would mirror it.
        pct.TextAlignment = Strings.IsRtl ? TextAlignment.Left : TextAlignment.Right;
        pct.VerticalAlignment = VerticalAlignment.Center;
        return pct;
    }

    private static FrameworkElement BarAndPct(LoadInfo load, RowSpec spec)
    {
        var panel = new StackPanel { Orientation = Orientation.Horizontal, Spacing = spec.LoadGap };
        panel.Children.Add(Bar(load, spec.BarW, spec.BarH));
        panel.Children.Add(Pct(load, spec.PctSize, spec.PctLine));
        return panel;
    }

    /// <summary>
    /// Ledger's meter: 50x8, masked into ten 4px cells 1px apart, the track
    /// the border colour and the fill the level's, square-cornered. In a
    /// node the percentage is the body face (font-family: inherit).
    /// </summary>
    private static FrameworkElement Segments(LoadInfo load, RowSpec spec, bool inNode)
    {
        // 50px: ten 4px cells 1px apart, and the last 1px of the mask.
        var cells = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 1, Width = spec.BarW, Tag = "load-bar", VerticalAlignment = VerticalAlignment.Center, FlowDirection = Strings.IsRtl ? FlowDirection.RightToLeft : FlowDirection.LeftToRight };
        var fill = spec.BarW * load.Pct / 100;
        for (var i = 0; i < 10; i++)
        {
            var covered = Math.Clamp(fill - i * 5.0, 0, 4);
            var cell = new Border { Width = 4, Height = spec.BarH }.ThemeBrush(Border.BackgroundProperty, "Border");
            if (covered > 0)
            {
                cell.Child = new Border { Width = covered, HorizontalAlignment = HorizontalAlignment.Left }
                    .ThemeBrush(Border.BackgroundProperty, LevelToken(load.Level));
            }
            cells.Children.Add(cell);
        }
        var panel = new StackPanel { Orientation = Orientation.Horizontal, Spacing = spec.LoadGap };
        panel.Children.Add(cells);
        panel.Children.Add(inNode ? Pct(load, spec.PctSize, 14) : Pct(load, spec.PctSize, spec.PctLine, spec.PctMono ? Ui.Mono : null));
        return panel;
    }

    /// <summary>Chips: a 7px dot in the level's colour inside a 3px ring of its glow, or 2px of white on the accent.</summary>
    private static FrameworkElement Dot(LoadInfo load, bool onAccent)
    {
        var (color, glow) = load.Level switch
        {
            "high" => (ThemeManager.Token("DangerColor"), Color.FromArgb(46, 244, 63, 94)),
            "mid" => (ThemeManager.Token("WarningColor"), ThemeManager.Token("WarningGlow")),
            _ => (ThemeManager.Token("SuccessColor"), Color.FromArgb(46, 16, 185, 129)),
        };
        var spread = onAccent ? 2 : 3;
        var cell = new Grid { Width = 7, Height = 7, Tag = "load-bar", VerticalAlignment = VerticalAlignment.Center };
        cell.Children.Add(new Ellipse
        {
            Width = 7 + 2.0 * spread,
            Height = 7 + 2.0 * spread,
            Margin = new Thickness(-spread),
            Fill = new SolidColorBrush(onAccent ? Color.FromArgb(255, 255, 255, 255) : glow),
        });
        cell.Children.Add(new Ellipse { Width = 7, Height = 7, Fill = new SolidColorBrush(color) });
        return cell;
    }

    /// <summary>Sheet and the drawer's picker: the percentage after a 6px dot in the level's colour.</summary>
    private static FrameworkElement PctDot(LoadInfo load, RowSpec spec)
    {
        var panel = new StackPanel { Orientation = Orientation.Horizontal, Spacing = spec.LoadGap, MinWidth = 30, Tag = "load-pct" };
        panel.Children.Add(new Ellipse { Width = 6, Height = 6, VerticalAlignment = VerticalAlignment.Center }
            .ThemeBrush(Shape.FillProperty, LevelToken(load.Level)));
        var pct = Ui.Text(load.Label, spec.PctSize, spec.PctLine, "TextMuted");
        pct.VerticalAlignment = VerticalAlignment.Center;
        panel.Children.Add(pct);
        return panel;
    }

    private static readonly Color White = Color.FromArgb(255, 255, 255, 255);
    private static readonly Color WhiteTrack = Color.FromArgb(51, 255, 255, 255);

    private static TextBlock PosterPct(LoadInfo load)
    {
        var pct = new TextBlock
        {
            Tag = "load-pct",
            Text = load.Label,
            FontFamily = Ui.Body,
            FontSize = 18.4,
            FontWeight = FontWeights.Black,
            CharacterSpacing = Ui.Cursive ? 0 : -20,
            LineHeight = 25,
            LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
            MinWidth = 30,
            TextAlignment = Strings.IsRtl ? TextAlignment.Left : TextAlignment.Right,
            Foreground = new SolidColorBrush(White),
            VerticalAlignment = VerticalAlignment.Center,
        };
        return pct;
    }

    /// <summary>Poster: column-reverse, aligned to the end: the 1.15rem/800 percentage over a 38x3 bar.</summary>
    private static FrameworkElement PosterLoad(LoadInfo load)
    {
        var panel = new StackPanel { Spacing = 3, HorizontalAlignment = HorizontalAlignment.Right };
        var pct = PosterPct(load);
        pct.HorizontalAlignment = HorizontalAlignment.Right;
        panel.Children.Add(pct);
        var bar = Bar(load, 38, 3, WhiteTrack);
        bar.HorizontalAlignment = HorizontalAlignment.Left;
        panel.Children.Add(bar);
        return panel;
    }

    /// <summary>A poster node: the row of the base rule (bar, then the percentage) in poster's colours.</summary>
    private static FrameworkElement PosterNodeLoad(LoadInfo load)
    {
        var panel = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 6 };
        panel.Children.Add(Bar(load, 38, 3, WhiteTrack));
        panel.Children.Add(PosterPct(load));
        return panel;
    }

    /// <summary>The drawer's hero: a column, gap 4px, centred: the 42x5 bar over the percentage.</summary>
    private static FrameworkElement Column(LoadInfo load)
    {
        var panel = new StackPanel { Spacing = 4 };
        var bar = Bar(load, 42, 5);
        bar.HorizontalAlignment = HorizontalAlignment.Center;
        panel.Children.Add(bar);
        var pct = Pct(load, 11.52, 15);
        pct.HorizontalAlignment = HorizontalAlignment.Center;
        panel.Children.Add(pct);
        return panel;
    }

    /// <summary>.region-node-badge / .region-entry-badge: accent caps in an accent outline.</summary>
    public static Border Badge(string text, double radius)
    {
        var label = new TextBlock
        {
            Text = Strings.Upper(text),
            FontFamily = Ui.Body,
            FontSize = 8,
            FontWeight = FontWeights.Bold,
            LineHeight = 11,
            LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
            Foreground = Ui.Accent,
        }.Tracked(0.11);
        return new Border
        {
            Child = label,
            Padding = Ui.Phys(5, 1, 5, 1),
            CornerRadius = new CornerRadius(radius),
            BorderThickness = new Thickness(1),
            BorderBrush = Ui.Accent,
            VerticalAlignment = VerticalAlignment.Center,
        };
    }

    /// <summary>clip-path: circle(r) at the element's centre.</summary>
    public static void ClipCircle(FrameworkElement el, double r)
    {
        var visual = ElementCompositionPreview.GetElementVisual(el);
        var compositor = visual.Compositor;
        var circle = compositor.CreateEllipseGeometry();
        circle.Radius = new Vector2((float)r, (float)r);
        circle.Center = new Vector2((float)el.ActualWidth / 2, (float)el.ActualHeight / 2);
        visual.Clip = compositor.CreateGeometricClip(circle);
        el.SizeChanged += (_, e) => circle.Center = new Vector2((float)e.NewSize.Width / 2, (float)e.NewSize.Height / 2);
    }

    /// <summary>text-shadow: a drop shadow cast by the text's own glyphs.</summary>
    public static void TextShadow(TextBlock text, double dx, double dy, double blur, double alpha)
    {
        text.Loaded += (_, _) =>
        {
            if (text.Parent is not Panel host)
            {
                return;
            }
            var canvas = new Canvas { IsHitTestVisible = false };
            Grid.SetColumn(canvas, Grid.GetColumn(text));
            Grid.SetRow(canvas, Grid.GetRow(text));
            host.Children.Insert(host.Children.IndexOf(text), canvas);
            var compositor = ElementCompositionPreview.GetElementVisual(text).Compositor;
            var sprite = compositor.CreateSpriteVisual();
            var shadow = compositor.CreateDropShadow();
            shadow.Mask = text.GetAlphaMask();
            shadow.BlurRadius = (float)blur;
            shadow.Offset = new Vector3((float)dx, (float)dy, 0);
            shadow.Color = Color.FromArgb(255, 0, 0, 0);
            shadow.Opacity = (float)alpha;
            sprite.Shadow = shadow;
            void Place()
            {
                var at = text.TransformToVisual(canvas).TransformPoint(default);
                sprite.Offset = new Vector3((float)at.X, (float)at.Y, 0);
                sprite.Size = new Vector2((float)text.ActualWidth, (float)text.ActualHeight);
            }
            ElementCompositionPreview.SetElementChildVisual(canvas, sprite);
            text.SizeChanged += (_, _) => Place();
            canvas.SizeChanged += (_, _) => Place();
            Place();
        };
    }
}

/// <summary>
/// Poster's backdrop: the row's flag at 130% of its width, centred, behind
/// a dark wash, blurred and saturated (filter: blur(18px) saturate(1.5),
/// 0.45; hovered blur(12px) saturate(1.7), 0.7; current 0.75; 0.2s). XAML
/// has no filter, so the flag is rendered a few pixels per sigma, saturated
/// and blurred on the CPU (ModalBackdrop's Gaussian), and stretched back:
/// the stretch's smoothing is far finer than the blur.
/// </summary>
internal sealed class PosterFlag : Grid
{
    // Samples per sigma: enough that the stretch between them doesn't show.
    private const double PerSigma = 3;

    private readonly VectorIcon source;
    private readonly Canvas sourceHost = new() { Opacity = 0, IsHitTestVisible = false };
    private readonly Canvas layer = new() { IsHitTestVisible = false };
    private readonly Image rest = new() { Stretch = Stretch.Fill };
    private readonly Image lifted = new() { Stretch = Stretch.Fill };
    private bool hover;
    private bool current;
    private int generation;

    public PosterFlag(string? svg, string country, double radius)
    {
        IsHitTestVisible = false;
        // CSS backgrounds and left: -15% are physical; so is this layer.
        FlowDirection = FlowDirection.LeftToRight;
        source = new VectorIcon { Flag = svg is null ? country : null, Markup = svg };
        sourceHost.Children.Add(source);
        foreach (var image in new[] { rest, lifted })
        {
            image.Opacity = 0;
            image.OpacityTransition = new ScalarTransition { Duration = TimeSpan.FromMilliseconds(200) };
            layer.Children.Add(image);
        }
        Children.Add(sourceHost);
        Children.Add(layer);
        // ::after: linear-gradient(90deg, rgba(10,9,9,.75) 0%, rgba(10,9,9,.2) 60%, rgba(10,9,9,.6) 100%)
        Children.Add(new Border
        {
            Background = new LinearGradientBrush
            {
                StartPoint = new Windows.Foundation.Point(0, 0.5),
                EndPoint = new Windows.Foundation.Point(1, 0.5),
                GradientStops =
                {
                    new GradientStop { Color = Color.FromArgb(191, 10, 9, 9), Offset = 0 },
                    new GradientStop { Color = Color.FromArgb(51, 10, 9, 9), Offset = 0.6 },
                    new GradientStop { Color = Color.FromArgb(153, 10, 9, 9), Offset = 1 },
                },
            },
        });
        SizeChanged += (_, _) => _ = Lay();
        Loaded += (_, _) =>
        {
            PickerRow.ClipRounded(this, (float)Math.Max(radius, 0));
            _ = Lay();
        };
    }

    public void SetState(bool hover, bool current)
    {
        this.hover = hover;
        this.current = current;
        if (rest.Source is null)
        {
            return;
        }
        rest.Opacity = hover ? 0 : current ? 0.75 : 0.45;
        lifted.Opacity = hover ? 0.7 : 0;
    }

    private async Task Lay()
    {
        if (ActualWidth <= 0 || XamlRoot is null)
        {
            return;
        }
        var run = ++generation;
        // The row's padding box: the flag 130% as wide, at its 30:21 ratio, centred.
        var w = ActualWidth * 1.3;
        var h = w * 21 / 30;
        var left = -0.15 * ActualWidth;
        var top = (ActualHeight - h) / 2;
        await Draw(rest, w, h, left, top, 18, 1.5, run);
        await Draw(lifted, w, h, left, top, 12, 1.7, run);
        if (run == generation)
        {
            SetState(hover, current);
        }
    }

    private async Task Draw(Image image, double w, double h, double left, double top, double blur, double saturate, int run)
    {
        var step = blur / PerSigma;
        var sw = Math.Max(2, (int)Math.Ceiling(w / step));
        var sh = Math.Max(2, (int)Math.Ceiling(h / step));
        var scale = XamlRoot?.RasterizationScale ?? 1;
        source.Width = sw / scale;
        source.Height = sh / scale;
        source.UpdateLayout();
        var rtb = new Microsoft.UI.Xaml.Media.Imaging.RenderTargetBitmap();
        try
        {
            await rtb.RenderAsync(source, sw, sh);
        }
        catch (ArgumentException)
        {
            return;
        }
        if (run != generation || rtb.PixelWidth == 0)
        {
            return;
        }
        var pixels = System.Runtime.InteropServices.WindowsRuntime.WindowsRuntimeBufferExtensions.ToArray(await rtb.GetPixelsAsync());
        var pw = rtb.PixelWidth;
        var ph = rtb.PixelHeight;
        // Three sigmas of clear room each side, for the blur to spread into.
        var pad = (int)Math.Ceiling(3 * PerSigma);
        var bw = pw + 2 * pad;
        var bh = ph + 2 * pad;
        var buffer = new float[bw * bh * 4];
        ModalBackdrop.Over(buffer, bw, bh, pixels, pw, ph, pad, pad);
        Saturate(buffer, saturate);
        ModalBackdrop.Blur(buffer, bw, bh, PerSigma);
        var bytes = new byte[buffer.Length];
        for (var i = 0; i < bytes.Length; i++)
        {
            bytes[i] = (byte)Math.Clamp(Math.Round(buffer[i]), 0, 255);
        }
        var bmp = new Microsoft.UI.Xaml.Media.Imaging.WriteableBitmap(bw, bh);
        using (var stream = System.Runtime.InteropServices.WindowsRuntime.WindowsRuntimeBufferExtensions.AsStream(bmp.PixelBuffer))
        {
            stream.Write(bytes, 0, bytes.Length);
        }
        bmp.Invalidate();
        if (run != generation)
        {
            return;
        }
        var sx = w / pw;
        var sy = h / ph;
        image.Source = bmp;
        image.Width = bw * sx;
        image.Height = bh * sy;
        Canvas.SetLeft(image, left - pad * sx);
        Canvas.SetTop(image, top - pad * sy);
    }

    /// <summary>saturate(s) on premultiplied BGRA: the matrix's rows sum to 1, so alpha factors out.</summary>
    private static void Saturate(float[] buf, double s)
    {
        float rr = (float)(0.213 + 0.787 * s), rg = (float)(0.715 - 0.715 * s), rb = (float)(0.072 - 0.072 * s);
        float gr = (float)(0.213 - 0.213 * s), gg = (float)(0.715 + 0.285 * s), gb = (float)(0.072 - 0.072 * s);
        float br = (float)(0.213 - 0.213 * s), bg = (float)(0.715 - 0.715 * s), bb = (float)(0.072 + 0.928 * s);
        for (var i = 0; i < buf.Length; i += 4)
        {
            float b = buf[i], g = buf[i + 1], r = buf[i + 2], a = buf[i + 3];
            buf[i] = Math.Clamp(br * r + bg * g + bb * b, 0, a);
            buf[i + 1] = Math.Clamp(gr * r + gg * g + gb * b, 0, a);
            buf[i + 2] = Math.Clamp(rr * r + rg * g + rb * b, 0, a);
        }
    }
}

/// <summary>
/// The picker's pieces for the layouts with a picker of their own: the
/// .region-wrap with its chevron and nodes, the node rows, the group's
/// container and its heading.
/// </summary>
internal static class RegionPicker
{
    private static readonly Color White = Color.FromArgb(255, 255, 255, 255);

    /// <summary>A group's region: a row, or a wrap of a region with several nodes.</summary>
    public static FrameworkElement Region(Views.PickerRegion region, RegionLayout layout, PickerRow.Hooks hooks)
    {
        if (region.Nodes.Count < 2)
        {
            var row = RegionRowView.Build(region.Row, layout, RowPlace.Picker);
            row.Click += (_, _) => hooks.Activated?.Invoke(region.Row, null);
            AriaView.Apply(row, region.Row.A11y);
            return row;
        }
        return Wrap(region, layout, hooks);
    }

    private static FrameworkElement Wrap(Views.PickerRegion region, RegionLayout layout, PickerRow.Hooks hooks)
    {
        var current = region.Row.Current;
        var head = RegionRowView.Build(region.Row, layout, RowPlace.Head, inCurrentWrap: current);
        head.Click += (_, _) => hooks.Activated?.Invoke(region.Row, null);
        AriaView.Apply(head, region.Row.A11y);

        var wrap = new Border { Tag = "region-wrap", UseLayoutRounding = false };
        var stack = new StackPanel();
        var headGrid = new Grid { Tag = "region-head" };
        headGrid.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        headGrid.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        headGrid.Children.Add(head);

        // .region-expand: the chevron, as wide as the layout makes it.
        var chevron = new VectorIcon { Icon = "disclosureChevron", Width = 15, Height = 15 };
        var rotate = new RotateTransform { Angle = region.Expanded ? 180 : 0 };
        chevron.RenderTransform = rotate;
        chevron.RenderTransformOrigin = new Windows.Foundation.Point(0.5, 0.5);
        var expand = new AriaButton
        {
            Tag = "region-expand",
            Content = chevron,
            Padding = new Thickness(0),
            BorderThickness = new Thickness(0),
            VerticalAlignment = VerticalAlignment.Stretch,
            HorizontalContentAlignment = HorizontalAlignment.Center,
            VerticalContentAlignment = VerticalAlignment.Center,
            Template = ExpandTemplate(),
            Width = layout switch { RegionLayout.Ledger or RegionLayout.Chips => 32, RegionLayout.Sheet => 40, RegionLayout.Poster => 30, _ => 34 },
        };
        void Describe(bool open) =>
            AriaView.Apply(expand, region.ExpandA11y with { Expanded = open ? AriaTri.True : AriaTri.False });
        Describe(region.Expanded);
        Microsoft.UI.Xaml.Automation.AutomationProperties.SetAutomationId(expand, "region-expand-" + region.Row.Key);

        var nodes = Nodes(region, layout, hooks);
        nodes.Visibility = region.Expanded ? Visibility.Visible : Visibility.Collapsed;

        var expandHover = false;
        var wrapHover = false;
        void Paint()
        {
            var open = nodes.Visibility == Visibility.Visible;
            Brush Tok(string t) => new SolidColorBrush(ThemeManager.Token(t));
            var clear = new SolidColorBrush(Color.FromArgb(0, 0, 0, 0));
            // .region-expand:hover: the elevated surface and the accent; poster's
            // round button and the current chip's white outrank it.
            // Poster's own background outranks :hover.
            expand.Background = layout == RegionLayout.Poster
                ? new SolidColorBrush(Color.FromArgb(31, 255, 255, 255))
                : expandHover ? Tok("BgElevated") : clear;
            expand.Foreground = layout == RegionLayout.Poster || layout == RegionLayout.Chips && current
                ? new SolidColorBrush(White)
                : expandHover ? Ui.Accent : Tok("TextMuted");
            switch (layout)
            {
                case RegionLayout.Ledger:
                    wrap.BorderThickness = new Thickness(0, 0, 0, 1);
                    wrap.BorderBrush = Tok("Border");
                    break;
                case RegionLayout.Chips:
                    wrap.BorderThickness = new Thickness(1);
                    wrap.BorderBrush = current ? Ui.Accent : Tok("Border");
                    wrap.Background = current ? Ui.Accent : Tok("BgSurface");
                    wrap.CornerRadius = new CornerRadius(open ? 22 : Math.Max(wrap.ActualHeight, 41) / 2);
                    break;
                case RegionLayout.Sheet:
                    // The current region: its head in the glow, ringed in the accent.
                    headGrid.Background = current ? (Brush)Application.Current.Resources["AccentGlow"] : clear;
                    headGrid.CornerRadius = new CornerRadius(current ? 14 : 0);
                    break;
                case RegionLayout.Drawer:
                    wrap.CornerRadius = new CornerRadius(10);
                    // [data-current] comes after :hover at the same specificity.
                    wrap.Background = current ? (Brush)Application.Current.Resources["AccentGlow"] : wrapHover ? Tok("BgSurface") : clear;
                    break;
            }
        }
        expand.PointerEntered += (_, _) => { expandHover = true; Paint(); };
        expand.PointerExited += (_, _) => { expandHover = false; Paint(); };
        wrap.PointerEntered += (_, _) => { wrapHover = true; Paint(); };
        wrap.PointerExited += (_, _) => { wrapHover = false; Paint(); };
        wrap.ActualThemeChanged += (_, _) => Paint();
        wrap.SizeChanged += (_, _) => Paint();

        switch (layout)
        {
            case RegionLayout.Chips:
                // border-radius: 0 999px 999px 0, physical.
                expand.CornerRadius = Strings.IsRtl ? new CornerRadius(999, 0, 0, 999) : new CornerRadius(0, 999, 999, 0);
                break;
            case RegionLayout.Drawer:
                expand.CornerRadius = new CornerRadius(10);
                break;
            case RegionLayout.Poster:
                // Absolute: a 30px circle 12px in from the end, on the row's middle.
                expand.Height = 30;
                expand.CornerRadius = new CornerRadius(15);
                // right: 12px, physical.
                expand.HorizontalAlignment = Strings.IsRtl ? HorizontalAlignment.Left : HorizontalAlignment.Right;
                expand.VerticalAlignment = VerticalAlignment.Top;
                break;
        }

        Grid? posterLayer = null;
        if (layout == RegionLayout.Poster)
        {
            Grid.SetColumnSpan(head, 2);
            posterLayer = new Grid();
            posterLayer.Children.Add(stack);
            posterLayer.Children.Add(expand);
        }
        else
        {
            Grid.SetColumn(expand, 1);
            headGrid.Children.Add(expand);
        }
        if (layout is RegionLayout.Sheet or RegionLayout.Drawer && current)
        {
            // box-shadow: inset 0 0 0 1.5px var(--accent): round the head (sheet) or the whole wrap (drawer).
            var ring = new Border { BorderThickness = new Thickness(1.5), BorderBrush = Ui.Accent, IsHitTestVisible = false, CornerRadius = new CornerRadius(layout == RegionLayout.Sheet ? 14 : 10) };
            Grid.SetColumnSpan(ring, 2);
            if (layout == RegionLayout.Sheet)
            {
                headGrid.Children.Add(ring);
            }
            else
            {
                posterLayer = new Grid();
                posterLayer.Children.Add(stack);
                posterLayer.Children.Add(ring);
            }
        }

        void PlaceExpand()
        {
            if (layout == RegionLayout.Poster)
            {
                var open = nodes.Visibility == Visibility.Visible;
                // top: 50% of the wrap, margin-top -15px; 38px once its nodes show.
                var top = open ? 23 : head.ActualHeight / 2 - 15;
                expand.Margin = Ui.Phys(0, top, 12, 0);
            }
        }
        head.SizeChanged += (_, _) => PlaceExpand();

        void Turn(bool open)
        {
            if (open == (nodes.Visibility == Visibility.Visible))
            {
                return;
            }
            nodes.Visibility = open ? Visibility.Visible : Visibility.Collapsed;
            Describe(open);
            PlaceExpand();
            Paint();
            WrapPanel.SetFullLine(wrap, open);
            if (wrap.Parent is FrameworkElement parent)
            {
                parent.InvalidateMeasure();
            }
            // transform 0.2s cubic-bezier(0.32, 0.72, 0, 1)
            var anim = new Microsoft.UI.Xaml.Media.Animation.DoubleAnimationUsingKeyFrames();
            anim.KeyFrames.Add(new Microsoft.UI.Xaml.Media.Animation.SplineDoubleKeyFrame
            {
                KeyTime = TimeSpan.FromMilliseconds(200),
                Value = open ? 180 : 0,
                KeySpline = new Microsoft.UI.Xaml.Media.Animation.KeySpline { ControlPoint1 = new Windows.Foundation.Point(0.32, 0.72), ControlPoint2 = new Windows.Foundation.Point(0, 1) },
            });
            Microsoft.UI.Xaml.Media.Animation.Storyboard.SetTarget(anim, rotate);
            Microsoft.UI.Xaml.Media.Animation.Storyboard.SetTargetProperty(anim, "Angle");
            var sb = new Microsoft.UI.Xaml.Media.Animation.Storyboard();
            sb.Children.Add(anim);
            sb.Begin();
        }
        if (region.ExpandKey is { } key)
        {
            hooks.Expanders[key] = Turn;
        }
        expand.Click += (_, _) => hooks.Expand?.Invoke(region);

        stack.Children.Add(headGrid);
        stack.Children.Add(nodes);
        wrap.Child = posterLayer ?? (FrameworkElement)stack;
        WrapPanel.SetFullLine(wrap, region.Expanded);
        if (layout == RegionLayout.Chips)
        {
            // An opened chip takes the line: flex-basis 100%, max-width 420px.
            wrap.MaxWidth = 420;
        }
        if (layout is RegionLayout.Chips or RegionLayout.Drawer or RegionLayout.Sheet)
        {
            wrap.Loaded += (_, _) => ClipToCorners(wrap);
        }
        Paint();
        return wrap;
    }

    // A Border does not clip what it holds to its corners; overflow: hidden does.
    private static void ClipToCorners(Border wrap)
    {
        var visual = ElementCompositionPreview.GetElementVisual(wrap);
        var compositor = visual.Compositor;
        var geometry = compositor.CreateRoundedRectangleGeometry();
        void Update()
        {
            geometry.Size = new Vector2((float)wrap.ActualWidth, (float)wrap.ActualHeight);
            var r = (float)wrap.CornerRadius.TopLeft;
            geometry.CornerRadius = new Vector2(r, r);
        }
        Update();
        visual.Clip = compositor.CreateGeometricClip(geometry);
        wrap.SizeChanged += (_, _) => Update();
        wrap.RegisterPropertyChangedCallback(Border.CornerRadiusProperty, (_, _) => Update());
    }

    /// <summary>.region-nodes as the layout lays them out, padded and edged.</summary>
    private static Panel Nodes(Views.PickerRegion region, RegionLayout layout, PickerRow.Hooks hooks)
    {
        Panel panel = layout switch
        {
            RegionLayout.Chips => new WrapPanel { Spacing = 6, Centered = true, StretchLines = true },
            RegionLayout.Poster => new WrapPanel { Spacing = 6, StretchLines = true, GrowBasis = 200 },
            _ => new StackPanel(),
        };
        panel.Tag = "region-nodes";
        // Padding, physical: left, top, right, bottom.
        var pad = layout switch
        {
            RegionLayout.Ledger => new Thickness(46, 0, 0, 6),
            RegionLayout.Chips => new Thickness(10, 8, 10, 12),
            RegionLayout.Sheet => new Thickness(56, 4, 14, 8),
            RegionLayout.Poster => new Thickness(0, 8, 0, 0),
            _ => new Thickness(50, 0, 8, 6),
        };
        var host = new Border { Padding = Ui.Phys(pad), Child = panel };
        if (layout == RegionLayout.Sheet)
        {
            host.BorderThickness = new Thickness(0, 1, 0, 0);
            host.ThemeBrush(Border.BorderBrushProperty, "Border");
            host.ThemeBrush(Border.BackgroundProperty, "BgElevated");
        }
        else if (layout == RegionLayout.Chips)
        {
            // Chips keeps the base hairline above the nodes.
            host.BorderThickness = new Thickness(0, 1, 0, 0);
            host.ThemeBrush(Border.BorderBrushProperty, "BorderSubtle");
        }
        foreach (var node in region.Nodes)
        {
            panel.Children.Add(NodeRow(region.Row, node, layout, hooks));
        }
        var outer = new Grid { Tag = "region-nodes" };
        outer.Children.Add(host);
        return outer;
    }

    /// <summary>.region-node: the node id, its badge, the load at the end; gap 9px.</summary>
    private static FrameworkElement NodeRow(RegionRow region, Views.PickerNode node, RegionLayout layout, PickerRow.Hooks hooks)
    {
        var grid = new Grid();
        var id = Ui.Text(node.Id, 11.2, 13, "TextSecondary", Ui.Mono, tag: "region-node-id");
        id.VerticalAlignment = VerticalAlignment.Center;
        var cells = new List<(FrameworkElement, GridLength)> { (id, GridLength.Auto) };
        if (node.Badge is { } b)
        {
            var badge = RegionBits.Badge(b, layout == RegionLayout.Ledger ? 0 : 4);
            badge.Tag = "region-node-badge";
            badge.Margin = new Thickness(9, 0, 0, 0);
            cells.Add((badge, GridLength.Auto));
        }
        var auto = layout == RegionLayout.Chips;
        var free = new Border();
        if (!auto && !Strings.IsRtl)
        {
            cells.Add((free, new GridLength(1, GridUnitType.Star)));
        }
        if (node.Load is { } load)
        {
            var spec = RowSpec.For(layout, RowPlace.Picker);
            if (layout == RegionLayout.Sheet)
            {
                spec = spec with { LoadGap = 5 };
            }
            var l = RegionBits.Load(load, spec, false, inNode: true);
            l.Margin = new Thickness(9, 0, 0, 0);
            l.VerticalAlignment = VerticalAlignment.Center;
            cells.Add((l, GridLength.Auto));
        }
        if (!auto && Strings.IsRtl)
        {
            cells.Add((free, new GridLength(1, GridUnitType.Star)));
        }
        for (var i = 0; i < cells.Count; i++)
        {
            grid.ColumnDefinitions.Add(new ColumnDefinition { Width = cells[i].Item2 });
            Grid.SetColumn(cells[i].Item1, i);
            grid.Children.Add(cells[i].Item1);
        }
        var button = new AriaButton
        {
            Tag = "region-node",
            Content = grid,
            Template = NodeTemplate(),
            HorizontalAlignment = auto ? HorizontalAlignment.Left : HorizontalAlignment.Stretch,
            HorizontalContentAlignment = HorizontalAlignment.Stretch,
            VerticalContentAlignment = VerticalAlignment.Center,
            BorderThickness = new Thickness(0),
            CornerRadius = new CornerRadius(0),
            Background = new SolidColorBrush(Color.FromArgb(0, 0, 0, 0)),
        };
        // Padding and edges, physical: left, top, right, bottom.
        switch (layout)
        {
            case RegionLayout.Ledger:
                // padding-left 12px inside the 1px dashed border-left.
                button.Padding = Ui.Phys(13, 5, 4, 5);
                break;
            case RegionLayout.Chips:
                button.Padding = new Thickness(12, 5, 12, 5);
                button.BorderThickness = new Thickness(1);
                button.ThemeBrush(Control.BorderBrushProperty, "Border");
                button.ThemeBrush(Control.BackgroundProperty, "BgBase");
                button.SizeChanged += (_, e) => button.CornerRadius = new CornerRadius(e.NewSize.Height / 2);
                break;
            case RegionLayout.Poster:
                button.Padding = new Thickness(12, 10, 12, 10);
                button.BorderThickness = new Thickness(1);
                button.CornerRadius = new CornerRadius(12);
                button.ThemeBrush(Control.BorderBrushProperty, "Border");
                break;
            default:
                button.Padding = new Thickness(8);
                button.CornerRadius = new CornerRadius(8);
                break;
        }
        Grid? edge = null;
        if (layout == RegionLayout.Ledger)
        {
            // border-left: 1px dashed var(--border), physical.
            // On a Canvas, so the line takes no room of its own.
            edge = new Grid();
            var line = new Line { X1 = 0.5, Y1 = 0, X2 = 0.5, StrokeThickness = 1, StrokeDashArray = [3, 3], IsHitTestVisible = false }
                .ThemeBrush(Shape.StrokeProperty, "Border");
            var rail = new Canvas
            {
                Width = 1,
                HorizontalAlignment = Strings.IsRtl ? HorizontalAlignment.Right : HorizontalAlignment.Left,
                IsHitTestVisible = false,
                Children = { line },
            };
            button.SizeChanged += (_, e) => line.Y2 = e.NewSize.Height;
            edge.Children.Add(button);
            edge.Children.Add(rail);
        }
        var hover = false;
        void Paint()
        {
            // .region-node:hover: the elevated surface (not chips', whose own outranks it) and primary text.
            if (layout != RegionLayout.Chips)
            {
                button.Background = new SolidColorBrush(hover ? ThemeManager.Token("BgElevated") : Color.FromArgb(0, 0, 0, 0));
            }
            id.Foreground = new SolidColorBrush(ThemeManager.Token(hover ? "TextPrimary" : "TextSecondary"));
        }
        button.PointerEntered += (_, _) => { hover = true; Paint(); };
        button.PointerExited += (_, _) => { hover = false; Paint(); };
        Paint();
        AriaView.Apply(button, node.A11y);
        Microsoft.UI.Xaml.Automation.AutomationProperties.SetAutomationId(button, "region-node-" + node.Id);
        button.Click += (_, _) => hooks.Activated?.Invoke(region, node);
        return edge ?? (FrameworkElement)button;
    }

    private static ControlTemplate ExpandTemplate() =>
        (ControlTemplate)Microsoft.UI.Xaml.Markup.XamlReader.Load(
            "<ControlTemplate xmlns='http://schemas.microsoft.com/winfx/2006/xaml/presentation' TargetType='Button'>" +
            "<ContentPresenter Background='{TemplateBinding Background}' CornerRadius='{TemplateBinding CornerRadius}' Foreground='{TemplateBinding Foreground}'" +
            " Content='{TemplateBinding Content}' HorizontalContentAlignment='Center' VerticalContentAlignment='Center' AutomationProperties.AccessibilityView='Raw'>" +
            "<ContentPresenter.BackgroundTransition><BrushTransition Duration='0:0:0.14'/></ContentPresenter.BackgroundTransition></ContentPresenter>" +
            "</ControlTemplate>");

    private static ControlTemplate NodeTemplate() =>
        (ControlTemplate)Microsoft.UI.Xaml.Markup.XamlReader.Load(
            "<ControlTemplate xmlns='http://schemas.microsoft.com/winfx/2006/xaml/presentation' TargetType='Button'>" +
            "<ContentPresenter Background='{TemplateBinding Background}' BorderBrush='{TemplateBinding BorderBrush}' BorderThickness='{TemplateBinding BorderThickness}'" +
            " CornerRadius='{TemplateBinding CornerRadius}' Padding='{TemplateBinding Padding}' Foreground='{TemplateBinding Foreground}'" +
            " Content='{TemplateBinding Content}' HorizontalContentAlignment='Stretch' VerticalContentAlignment='Center' AutomationProperties.AccessibilityView='Raw'>" +
            "<ContentPresenter.BackgroundTransition><BrushTransition Duration='0:0:0.14'/></ContentPresenter.BackgroundTransition></ContentPresenter>" +
            "</ControlTemplate>");
}
