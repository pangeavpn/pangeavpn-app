using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Input;
using Microsoft.UI.Xaml.Media;
using PangeaVPN.Controls;
using PangeaVPN.Core;

namespace PangeaVPN.Views;

/// <summary>
/// The multihop entry popover (#multihopEntryPop): Auto, then each
/// entry-capable region as a chip; the exit's own region is disabled. It
/// closes on a pointer press outside it and its anchor, and on Escape.
/// </summary>
public sealed partial class MultihopPopoverView : UserControl
{
    private FrameworkElement? anchor;
    private UIElement? pointerSource;
    private IReadOnlyList<EntryChip> chipsShown = [];

    public MultihopPopoverView()
    {
        InitializeComponent();
        MultihopEntryLabel.Text = Strings.Upper(Strings.T("multihop.entry"));
        MultihopEntryLabel.Tracked(0.15);
        AutomationProperties.SetName(MultihopEntryPop, Strings.T("multihop.entry"));
        AutomationProperties.SetName(MultihopEntryChips, Strings.T("multihop.entry"));
    }

    /// <summary>
    /// Opened and closed by the presenter (#multihopEntryPop[hidden]): chips,
    /// presses outside and Escape only report.
    /// </summary>
    public bool Driven { get; set; }

    /// <summary>A chip was chosen: the entry region's key, or null for Auto.</summary>
    public event Action<string?>? EntryChosen;

    /// <summary>A chip was clicked (driven only).</summary>
    public event Action<EntryChip>? ChipClicked;

    /// <summary>The pointer went down outside the popover and its anchor (driven only).</summary>
    public event Action? OutsidePressed;

    public event Action? Closed;

    public bool IsOpen => Visibility == Visibility.Visible;

    /// <summary>renderMultihopControls: the chips and the hint (empty hides it).</summary>
    public void Render(IReadOnlyList<EntryChip> chips, string hint)
    {
        MultihopEntryHint.Text = hint;
        MultihopEntryHint.Visibility = string.IsNullOrEmpty(hint) ? Visibility.Collapsed : Visibility.Visible;
        if (chips.SequenceEqual(chipsShown))
        {
            return;
        }
        chipsShown = chips;
        MultihopEntryChips.Children.Clear();
        foreach (var chip in chips)
        {
            MultihopEntryChips.Children.Add(Chip(chip));
        }
        MultihopEntryHint.Text = hint;
        MultihopEntryHint.Visibility = string.IsNullOrEmpty(hint) ? Visibility.Collapsed : Visibility.Visible;
    }

    private Button Chip(EntryChip chip)
    {
        var content = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 7 };
        if (chip.Country is { } country)
        {
            content.Children.Add(PickerRow.Flag(country, 20, 14, 2, "multihop-chip-flag", chip.FlagSvg));
        }
        else
        {
            // .multihop-chip-auto: a 14px accent sparkle centred in a 20x14 box.
            content.Children.Add(new Grid
            {
                Tag = "multihop-chip-auto",
                Width = 20,
                Height = 14,
                Children =
                {
                    new VectorIcon
                    {
                        Markup = "<svg viewBox=\"0 0 24 24\" fill=\"currentColor\"><path d=\"M12 3l1.9 5.6 5.6 1.9-5.6 1.9L12 18l-1.9-5.6-5.6-1.9 5.6-1.9z\"/></svg>",
                        Width = 14,
                        Height = 14,
                        Foreground = Ui.Accent,
                    },
                },
            });
        }
        content.Children.Add(new TextBlock
        {
            Text = chip.Name,
            Tag = "multihop-chip-name",
            LineHeight = 16,
            LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
            VerticalAlignment = VerticalAlignment.Center,
        });
        var button = new Button
        {
            Style = (Style)Application.Current.Resources["MultihopChip"],
            Tag = "multihop-chip",
            Padding = Ui.Phys(8, 6, 11, 6),
            Content = content,
            IsEnabled = !chip.Blocked,
        };
        if (chip.Selected)
        {
            // [aria-checked="true"]: the accent border on the accent glow, primary text.
            button.BorderBrush = Ui.Accent;
            button.Background = (Brush)Application.Current.Resources["AccentGlow"];
            button.ThemeBrush(Control.ForegroundProperty, "TextPrimary");
        }
        if (chip.Title is { } title)
        {
            ToolTipService.SetToolTip(button, title);
        }
        AutomationProperties.SetName(button, chip.Name);
        AutomationProperties.SetAutomationId(button, "multihop-chip-" + (chip.Country is null ? "auto" : chip.Name));
        button.Click += (_, _) =>
        {
            if (Driven)
            {
                ChipClicked?.Invoke(chip);
                return;
            }
            EntryChosen?.Invoke(chip.Country is null ? null : chip.Key);
        };
        return button;
    }

    /// <summary>
    /// openEntryPop: 6px under the anchor, from the card's start edge to 20px
    /// short of its end, at most down to 12px above the card's bottom (never
    /// under 120px).
    /// </summary>
    public void Open(FrameworkElement card, FrameworkElement anchor)
    {
        this.anchor = anchor;
        if (Parent is not FrameworkElement root)
        {
            return;
        }
        // Bounds in the root's own flow: x runs from its start edge, mirrored under RTL.
        var c = card.TransformToVisual(root).TransformBounds(new Windows.Foundation.Rect(0, 0, card.ActualWidth, card.ActualHeight));
        var a = anchor.TransformToVisual(root).TransformBounds(new Windows.Foundation.Rect(0, 0, anchor.ActualWidth, anchor.ActualHeight));
        var top = a.Bottom - c.Top + 6;
        PopHost.Margin = new Thickness(c.Left, c.Top + top, 0, 0);
        PopHost.Width = Math.Max(0, c.Width - 20);
        MultihopEntryPop.MaxHeight = Math.Max(120, c.Height - top - 12);
        Visibility = Visibility.Visible;
        PopScroll.ChangeView(null, 0, null, true);
        pointerSource = XamlRoot?.Content;
        pointerSource?.AddHandler(PointerPressedEvent, new PointerEventHandler(OnPointerPressed), true);
        pointerSource?.AddHandler(KeyDownEvent, new KeyEventHandler(OnKeyDown), true);
    }

    public void Close()
    {
        if (!IsOpen)
        {
            return;
        }
        Visibility = Visibility.Collapsed;
        pointerSource?.RemoveHandler(PointerPressedEvent, new PointerEventHandler(OnPointerPressed));
        pointerSource?.RemoveHandler(KeyDownEvent, new KeyEventHandler(OnKeyDown));
        Closed?.Invoke();
    }

    private static bool Hits(FrameworkElement? el, PointerRoutedEventArgs e)
    {
        if (el is null || el.ActualWidth <= 0)
        {
            return false;
        }
        var p = e.GetCurrentPoint(el).Position;
        return p.X >= 0 && p.Y >= 0 && p.X <= el.ActualWidth && p.Y <= el.ActualHeight;
    }

    private void OnPointerPressed(object sender, PointerRoutedEventArgs e)
    {
        if (!Hits(MultihopEntryPop, e) && !Hits(anchor, e))
        {
            if (Driven)
            {
                OutsidePressed?.Invoke();
                return;
            }
            Close();
        }
    }

    private void OnKeyDown(object sender, KeyRoutedEventArgs e)
    {
        // Driven: the window sends Escape to the presenter, which closes it.
        if (!Driven && e.Key == Windows.System.VirtualKey.Escape)
        {
            e.Handled = true;
            Close();
            anchor?.Focus(FocusState.Keyboard);
        }
    }
}
