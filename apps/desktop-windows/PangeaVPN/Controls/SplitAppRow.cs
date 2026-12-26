using System.Runtime.InteropServices.WindowsRuntime;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Animation;
using Microsoft.UI.Xaml.Media.Imaging;
using PangeaVPN.Core;
using PangeaVPN.Theme;
using Windows.Storage.Streams;

namespace PangeaVPN.Controls;

/// <summary>
/// .option-row.option-row-toggle.split-app-row: one app of the excluded-apps
/// picker, as split.go's splitRowFor builds it and syncSplitRow keeps it:
/// the icon (the app's own once the presenter has fetched it, else the app
/// or folder glyph), the name with its FOLDER badge, the path in mono, the
/// note under it and the switch. padding 8px 12px, gap 12px, a hairline
/// (accent while switched on, danger while the service rejected it),
/// radius 12px, bg-surface (bg-elevated on hover). A row stands for one
/// element for as long as the presenter keeps it: <see cref="Update"/>
/// redraws it in place, so its switch keeps focus across patches.
/// </summary>
public sealed class SplitAppRow : UserControl
{
    // Decoded icons by data URL: each visit to the picker makes its rows
    // anew, and the same few dozen icons come back every time.
    private static readonly System.Collections.Concurrent.ConcurrentDictionary<string, BitmapImage> Decoded = new();

    private readonly UiActions ui;
    private readonly Border box = new();
    private readonly Grid icon = new() { Width = 24, Height = 24, Tag = "split-app-icon", VerticalAlignment = VerticalAlignment.Center };
    private readonly TextBlock name;
    private readonly Border badge;
    private readonly TextBlock badgeText;
    private readonly TextBlock path;
    private readonly TextBlock note;
    private readonly StackPanel copy = new() { Tag = "option-copy", VerticalAlignment = VerticalAlignment.Center };
    private readonly SwitchBox toggle;
    private string? drawnIcon;
    private string? drawnSignature;
    private string? painted;
    private string? noteTone;
    // data-full: the whole path, which the shown one may be trimmed from.
    private string fullPath = "";
    private bool invalid;
    private bool hover;
    private bool updating;
    private long toggleNid;

    public SplitAppRow(UiNode node, UiActions ui)
    {
        this.ui = ui;
        Nid = node.Nid;
        Tag = "split-app-row";
        IsTabStop = false;

        name = new TextBlock
        {
            Tag = "split-app-name",
            FontFamily = Ui.Body,
            FontSize = 13.6,
            FontWeight = Microsoft.UI.Text.FontWeights.SemiBold,
            LineHeight = 18,
            LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
            TextWrapping = TextWrapping.NoWrap,
            TextTrimming = TextTrimming.CharacterEllipsis,
            // dir="auto": a Hebrew or Arabic app name reads right to left.
            TextReadingOrder = TextReadingOrder.DetectFromContent,
            IsDoubleTapEnabled = false,
        }.WithThemeForeground("TextPrimary");

        // .split-badge: padding 1px 6px, a pill, bg-elevated, text-secondary, 0.62rem/600.
        badgeText = Ui.Text("", 9.92, 13, "TextSecondary", weight: Microsoft.UI.Text.FontWeights.SemiBold);
        badge = new Border
        {
            Tag = "split-badge",
            Padding = new Thickness(6, 1, 6, 1),
            CornerRadius = new CornerRadius(8),
            VerticalAlignment = VerticalAlignment.Center,
            Child = badgeText,
            Visibility = Visibility.Collapsed,
        }.WithThemeBackground("BgElevated");

        var titleLine = new TitleLine { Tag = "option-title-line" };
        titleLine.Children.Add(name);
        titleLine.Children.Add(badge);

        // .split-app-path: margin-top 2px, mono 0.66rem at the desc's 1.4,
        // one line, left-aligned and left to right in every language
        // (dir="ltr"). The presenter trims it from the middle once it knows
        // the room it has; the ellipsis at the end covers the frame before.
        path = new TextBlock
        {
            Tag = "split-app-path",
            Margin = new Thickness(0, 2, 0, 0),
            FontFamily = new FontFamily("Cascadia Mono, Consolas"),
            FontSize = 10.56,
            LineHeight = 14.78,
            LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
            TextWrapping = TextWrapping.NoWrap,
            TextTrimming = TextTrimming.CharacterEllipsis,
            FlowDirection = FlowDirection.LeftToRight,
            TextAlignment = TextAlignment.Left,
        }.WithThemeForeground("TextMuted");

        // .split-app-note: margin-top 3px, 0.74rem at 1.35, muted (warning, danger by tone).
        note = new TextBlock
        {
            Tag = "split-app-note",
            Margin = new Thickness(0, 3, 0, 0),
            FontFamily = Ui.Body,
            FontSize = 11.84,
            LineHeight = 15.98,
            LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
            TextWrapping = TextWrapping.Wrap,
            Visibility = Visibility.Collapsed,
        };

        copy.Children.Add(titleLine);
        copy.Children.Add(path);
        copy.Children.Add(note);

        toggle = new SwitchBox
        {
            Style = (Style)Application.Current.Resources["SwitchBoxStyle"],
            VerticalAlignment = VerticalAlignment.Center,
        };
        // The switch is the checkbox: a flip, however it came (a click,
        // Space, the label, UI Automation), is a click on the element.
        // The presenter answers with the state it settled on.
        toggle.Checked += (_, _) => Flipped(true);
        toggle.Unchecked += (_, _) => Flipped(false);
        // The name is a <label for> the switch: a click on it flips the switch.
        CursorRoot.SetCursor(name, CssCursor.Pointer);
        name.Tapped += (_, _) =>
        {
            if (toggle.IsEnabled)
            {
                toggle.IsChecked = toggle.IsChecked != true;
                toggle.Focus(FocusState.Pointer);
            }
        };

        var grid = new Grid { ColumnSpacing = 12 };
        grid.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        grid.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        grid.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        grid.Children.Add(icon);
        Grid.SetColumn(copy, 1);
        grid.Children.Add(copy);
        Grid.SetColumn(toggle, 2);
        grid.Children.Add(toggle);

        box.Padding = new Thickness(12, 8, 12, 8);
        box.BorderThickness = new Thickness(1);
        box.CornerRadius = new CornerRadius(12);
        box.BackgroundTransition = new BrushTransition { Duration = TimeSpan.FromMilliseconds(140) };
        box.Child = grid;
        Content = box;
        PointerEntered += (_, _) => { hover = true; Paint(); };
        PointerExited += (_, _) => { hover = false; Paint(); };
        ActualThemeChanged += (_, _) =>
        {
            painted = null;
            Paint();
            PaintNote();
        };

        Update(node);
    }

    /// <summary>The row element's nid.</summary>
    public long Nid { get; }

    /// <summary>The path element's nid, which the presenter fits to <see cref="PathRoom"/>.</summary>
    public long PathNid { get; private set; }

    /// <summary>
    /// The path's box and the full path's width, in CSS pixels: the
    /// clientWidth and scrollWidth the presenter trims the path to, whole
    /// pixels as Chromium gives them. The box is the copy column's width
    /// (the path is a block): a text block's own width is its text's.
    /// </summary>
    public (double ClientWidth, double ScrollWidth) PathRoom
    {
        get
        {
            var full = new TextBlock
            {
                Text = fullPath,
                FontFamily = path.FontFamily,
                FontSize = path.FontSize,
                TextWrapping = TextWrapping.NoWrap,
            };
            full.Measure(new Windows.Foundation.Size(double.PositiveInfinity, double.PositiveInfinity));
            return (Math.Round(copy.ActualWidth), Math.Round(full.DesiredSize.Width));
        }
    }

    /// <summary>
    /// Redraws the row from its element as the presenter now has it. A
    /// connected app's page changes every second: a row whose element did
    /// not change is left alone.
    /// </summary>
    public void Update(UiNode node)
    {
        var signature = node.Signature();
        if (signature == drawnSignature)
        {
            return;
        }
        drawnSignature = signature;
        updating = true;
        try
        {
            var iconNode = node.FindClass("split-app-icon");
            var nameNode = node.FindClass("split-app-name");
            var badgeNode = node.FindClass("split-badge");
            var pathNode = node.FindClass("split-app-path");
            var noteNode = node.FindClass("split-app-note");
            var toggleNode = node.Find(n => n.Has("toggle-switch"));

            name.Text = nameNode?.TextContent ?? "";
            badge.Visibility = badgeNode is null ? Visibility.Collapsed : Visibility.Visible;
            if (badgeNode is not null)
            {
                badgeText.Text = badgeNode.TextContent;
                ToolTipService.SetToolTip(badge, badgeNode.Attr("title"));
            }

            PathNid = pathNode?.Nid ?? 0;
            fullPath = pathNode?.Attr("data-full") ?? pathNode?.TextContent ?? "";
            path.Text = pathNode?.TextContent ?? "";
            ToolTipService.SetToolTip(path, string.IsNullOrEmpty(pathNode?.Attr("title")) ? null : pathNode!.Attr("title"));

            var noteText = noteNode is null || noteNode.Hidden ? "" : noteNode.TextContent;
            note.Text = noteText;
            note.Visibility = noteText.Length > 0 ? Visibility.Visible : Visibility.Collapsed;
            noteTone = noteNode?.Attr("data-tone");
            PaintNote();

            DrawIcon(iconNode);

            if (toggleNode is not null)
            {
                if (toggleNode.Nid != toggleNid)
                {
                    toggleNid = toggleNode.Nid;
                    // The presenter focuses it (a browsed app's row): the request names this switch.
                    ui.Bind(toggleNode, toggle);
                }
                toggle.IsChecked = toggleNode.Checked == true;
                toggle.IsEnabled = !toggleNode.Disabled;
                invalid = toggleNode.Attr("aria-invalid") == "true";
                AriaView.Apply(toggle, toggleNode);
            }
            // .split-app-row[aria-busy="true"] { cursor: progress } while its write runs.
            CursorRoot.SetCursor(this, node.Attr("aria-busy") == "true" ? CssCursor.Progress : CssCursor.Default);
            Paint();
        }
        finally
        {
            updating = false;
        }
    }

    private void Flipped(bool on)
    {
        Paint();
        if (updating)
        {
            return;
        }
        // A switch whose write is still running ignores the click: the next
        // patch (the write's end) puts it back as the element has it.
        drawnSignature = null;
        if (ui.Document.ByNid(toggleNid) is { } n && n.Checked != on)
        {
            ui.Click(n);
        }
    }

    // .option-row:hover bg-elevated; the hairline accent while switched on,
    // danger while rejected (.split-app-row:has([aria-invalid="true"])).
    // Painted only when that changes: the background eases over 140ms, and
    // a new brush every patch would start that on every row every second.
    private void Paint()
    {
        var border = invalid ? "Danger" : toggle.IsChecked == true ? "Accent" : "BorderSubtle";
        var key = $"{hover}:{border}:{ActualTheme}:{ThemeManager.Accent}";
        if (key == painted)
        {
            return;
        }
        painted = key;
        box.Background = new SolidColorBrush(ThemeManager.Token(hover ? "BgElevated" : "BgSurface"));
        box.BorderBrush = border == "Accent" ? Ui.Accent : new SolidColorBrush(ThemeManager.Token(border));
    }

    private void PaintNote() =>
        note.Foreground = new SolidColorBrush(ThemeManager.Token(noteTone switch
        {
            "warn" => "Warning",
            "error" => "Danger",
            _ => "TextMuted",
        }));

    /// <summary>
    /// .split-app-icon: a 24px cell holding the app's icon (an img with a
    /// data URL, drawn 24px) or the glyph (svg, 20px in text-muted).
    /// </summary>
    private void DrawIcon(UiNode? cell)
    {
        var img = cell?.Find(n => n.Tag == "img");
        var svg = cell?.Find(n => n.Tag == "svg");
        var source = img?.Attr("src") is { Length: > 0 } src ? src : svg is null ? null : GlyphMarkup(svg);
        if (source == drawnIcon)
        {
            return;
        }
        drawnIcon = source;
        icon.Children.Clear();
        if (source is null)
        {
            return;
        }
        if (source.StartsWith("data:image/", StringComparison.Ordinal))
        {
            var image = new Image { Width = 24, Height = 24, Stretch = Stretch.Uniform };
            icon.Children.Add(image);
            _ = ShowImage(image, source);
            return;
        }
        icon.Children.Add(Glyph(source));
    }

    // .split-app-icon svg: 20px, centred, in the cell's text-muted.
    private static VectorIcon Glyph(string markup) => new VectorIcon
    {
        Width = 20,
        Height = 20,
        HorizontalAlignment = HorizontalAlignment.Center,
        VerticalAlignment = VerticalAlignment.Center,
        Markup = markup,
    }.ThemeBrush(Control.ForegroundProperty, "TextMuted");

    // The svg with its own paint attributes, which the strokes inherit.
    private static string GlyphMarkup(UiNode svg)
    {
        var attrs = string.Concat(new[] { "viewBox", "fill", "stroke", "stroke-width", "stroke-linecap", "stroke-linejoin" }
            .Where(a => svg.Attr(a) is not null)
            .Select(a => $" {a}=\"{System.Security.SecurityElement.Escape(svg.Attr(a))}\""));
        return $"<svg{attrs}>{svg.Svg}</svg>";
    }

    // An icon that does not decode leaves the glyph, as the img's error handler does.
    private async Task ShowImage(Image image, string dataUrl)
    {
        try
        {
            if (!Decoded.TryGetValue(dataUrl, out var bitmap))
            {
                var comma = dataUrl.IndexOf(',');
                var bytes = Convert.FromBase64String(dataUrl[(comma + 1)..]);
                using var stream = new InMemoryRandomAccessStream();
                await stream.WriteAsync(bytes.AsBuffer());
                stream.Seek(0);
                bitmap = new BitmapImage();
                await bitmap.SetSourceAsync(stream);
                if (Decoded.Count > 512)
                {
                    Decoded.Clear();
                }
                Decoded[dataUrl] = bitmap;
            }
            image.Source = bitmap;
        }
        catch (Exception e) when (e is FormatException or ArgumentException or System.Runtime.InteropServices.COMException)
        {
            if (drawnIcon == dataUrl)
            {
                icon.Children.Clear();
                icon.Children.Add(Glyph(AppGlyph));
            }
        }
    }

    // split.go's splitAppGlyph.
    private const string AppGlyph =
        "<svg viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"currentColor\" stroke-width=\"1.6\" stroke-linecap=\"round\" stroke-linejoin=\"round\">"
        + "<rect x=\"3.5\" y=\"4.5\" width=\"17\" height=\"15\" rx=\"3\"/><path d=\"M3.5 9h17\"/><path d=\"M7 6.8h.01M9.5 6.8h.01\"/></svg>";

    /// <summary>
    /// .option-title-line: flex, gap 6px, centred. The name shrinks
    /// (min-width 0, ellipsis) and the badge stays whole right after it.
    /// </summary>
    private sealed class TitleLine : Panel
    {
        private const double Gap = 6;

        protected override Windows.Foundation.Size MeasureOverride(Windows.Foundation.Size available)
        {
            var (name, badge) = (Children[0], Children[1]);
            badge.Measure(available);
            var room = badge.Visibility == Visibility.Visible ? badge.DesiredSize.Width + Gap : 0;
            name.Measure(new Windows.Foundation.Size(Math.Max(0, available.Width - room), available.Height));
            return new Windows.Foundation.Size(name.DesiredSize.Width + room, Math.Max(name.DesiredSize.Height, badge.DesiredSize.Height));
        }

        protected override Windows.Foundation.Size ArrangeOverride(Windows.Foundation.Size final)
        {
            var (name, badge) = (Children[0], Children[1]);
            var room = badge.Visibility == Visibility.Visible ? badge.DesiredSize.Width + Gap : 0;
            var width = Math.Min(name.DesiredSize.Width, Math.Max(0, final.Width - room));
            name.Arrange(new Windows.Foundation.Rect(0, (final.Height - name.DesiredSize.Height) / 2, width, name.DesiredSize.Height));
            badge.Arrange(new Windows.Foundation.Rect(width + Gap, (final.Height - badge.DesiredSize.Height) / 2,
                badge.DesiredSize.Width, badge.DesiredSize.Height));
            return final;
        }
    }
}
