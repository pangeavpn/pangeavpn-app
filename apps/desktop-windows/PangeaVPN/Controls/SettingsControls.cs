using System.Numerics;
using Microsoft.UI.Composition;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Controls.Primitives;
using Microsoft.UI.Xaml.Hosting;
using Microsoft.UI.Xaml.Input;
using Microsoft.UI.Xaml.Markup;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Animation;
using PangeaVPN.Core;

namespace PangeaVPN.Controls;

/// <summary>
/// {c:Tr Key=settings.title}: the renderer's data-i18n, resolved through
/// Strings.T when the XAML loads. Upper=True is text-transform: uppercase.
/// </summary>
[MarkupExtensionReturnType(ReturnType = typeof(string))]
public sealed class Tr : MarkupExtension
{
    public string Key { get; set; } = "";

    public bool Upper { get; set; }

    protected override object ProvideValue()
    {
        var s = Strings.T(Key);
        return Upper ? Strings.Upper(s) : s;
    }
}

/// <summary>
/// A radio whose look is one state out of hover, checked and disabled
/// together, as CSS resolves them (a checked rule declared after :hover beats
/// it). The template defines a "ViewStates" group with any of Idle, Over, On,
/// OnOver, Dim and OnDim; a missing state falls back to its plainer one.
/// The names differ from RadioButton's own so the base class never drives them.
/// </summary>
public class StateRadio : RadioButton
{
    private bool over;

    public StateRadio()
    {
        UseSystemFocusVisuals = false;
        PointerEntered += (_, _) => { over = true; Sync(); };
        PointerExited += (_, _) => { over = false; Sync(); };
        PointerCaptureLost += (_, _) => Sync();
        Checked += (_, _) => Sync();
        Unchecked += (_, _) => Sync();
        IsEnabledChanged += (_, _) => Sync();
        Loaded += (_, _) => Sync(false);
    }

    protected bool IsOver => over;

    // The element it draws says whether it is a radio or a button with a state.
    protected override Microsoft.UI.Xaml.Automation.Peers.AutomationPeer OnCreateAutomationPeer() => new AriaRadioPeer(this);

    protected override void OnApplyTemplate()
    {
        base.OnApplyTemplate();
        Sync(false);
    }

    protected virtual void Sync(bool animate = true)
    {
        var on = IsChecked == true;
        var state = !IsEnabled ? (on ? "OnDim" : "Dim") : on ? (over ? "OnOver" : "On") : over ? "Over" : "Idle";
        foreach (var s in Fallbacks(state))
        {
            try
            {
                if (VisualStateManager.GoToState(this, s, animate))
                {
                    break;
                }
            }
            catch (Exception ex)
            {
                UiLog.Write($"state: {GetType().Name} {Tag} {s} failed {ex.Message}");
                break;
            }
        }
        OnStateChanged(on, over && IsEnabled);
    }

    /// <summary>For looks the states cannot carry, such as an eased scale.</summary>
    protected virtual void OnStateChanged(bool on, bool hover)
    {
    }

    private static IEnumerable<string> Fallbacks(string state) => state switch
    {
        "OnOver" => ["OnOver", "On"],
        "OnDim" => ["OnDim", "On"],
        "Dim" => ["Dim", "Idle"],
        "Over" => ["Over", "Idle"],
        _ => [state],
    };
}

/// <summary>.settings-nav-item: an icon, the section's title and its current value.</summary>
public sealed class NavItem : StateRadio
{
    public static readonly DependencyProperty IconNameProperty = DependencyProperty.Register(
        nameof(IconName), typeof(string), typeof(NavItem), new PropertyMetadata(null));

    public static readonly DependencyProperty TitleProperty = DependencyProperty.Register(
        nameof(Title), typeof(string), typeof(NavItem), new PropertyMetadata(""));

    public static readonly DependencyProperty ValueProperty = DependencyProperty.Register(
        nameof(Value), typeof(string), typeof(NavItem), new PropertyMetadata("", (d, _) => ((NavItem)d).SyncValue()));

    private TextBlock? valueText;

    public NavItem()
    {
        GroupName = "settingsNav";
    }

    public string? IconName { get => (string?)GetValue(IconNameProperty); set => SetValue(IconNameProperty, value); }

    public string Title { get => (string)GetValue(TitleProperty); set => SetValue(TitleProperty, value); }

    public string Value { get => (string)GetValue(ValueProperty); set => SetValue(ValueProperty, value); }

    /// <summary>The id of the value span (setTransportValue → SetTransportValue).</summary>
    public string? ValueName { get; set; }

    /// <summary>data-settings-target: the section's x:Name.</summary>
    public string Target { get; set; } = "";

    protected override void OnApplyTemplate()
    {
        base.OnApplyTemplate();
        valueText = GetTemplateChild("ValueText") as TextBlock;
        if (valueText is not null && ValueName is not null)
        {
            valueText.Name = ValueName;
        }
        SyncValue();
        Sync(false);
        if (valueText?.Parent is FrameworkElement copy)
        {
            copy.SizeChanged -= OnCopySized;
            SizeChanged -= OnCopySized;
            SizeChanged += OnCopySized;
        }
    }

    // .settings-nav-copy is as wide as its text, but an ellipsized value
    // overflows it to the full column (min-width 0 on a flex item).
    private void OnCopySized(object sender, SizeChangedEventArgs e)
    {
        if (valueText?.Parent is not FrameworkElement copy || copy.Parent is not Grid grid)
        {
            return;
        }
        var column = grid.ActualWidth - grid.ColumnDefinitions[0].ActualWidth - grid.ColumnSpacing;
        var probe = new TextBlock
        {
            Text = valueText.Text,
            FontFamily = valueText.FontFamily,
            FontSize = valueText.FontSize,
            FontWeight = valueText.FontWeight,
        };
        probe.Measure(new Windows.Foundation.Size(double.PositiveInfinity, double.PositiveInfinity));
        var align = probe.DesiredSize.Width > column ? HorizontalAlignment.Stretch : HorizontalAlignment.Left;
        if (copy.HorizontalAlignment != align)
        {
            copy.HorizontalAlignment = align;
        }
    }

    // The value text takes the presenter's id as its Name, which a state
    // setter could no longer find, so its accent is set here.
    protected override void OnStateChanged(bool on, bool hover)
    {
        if (valueText is null)
        {
            return;
        }
        if (on)
        {
            valueText.Foreground = (Brush)Application.Current.Resources["Accent"];
        }
        else
        {
            valueText.ClearValue(TextBlock.ForegroundProperty);
        }
    }

    // .set-value:empty { display: none }
    private void SyncValue()
    {
        if (valueText is not null)
        {
            valueText.Visibility = string.IsNullOrEmpty(Value) ? Visibility.Collapsed : Visibility.Visible;
        }
    }
}

/// <summary>.accent-swatch: grows to 1.08 on hover over 120ms (CSS ease).</summary>
public sealed class AccentSwatch : StateRadio
{
    private bool scaled;

    public AccentSwatch()
    {
        GroupName = "accentSwatch";
    }

    public string Accent { get; set; } = "";

    private FrameworkElement? ring;
    private bool ringOn;

    protected override void OnApplyTemplate()
    {
        ring = GetTemplateChild("Ring") as FrameworkElement;
        base.OnApplyTemplate();
    }

    protected override void OnStateChanged(bool on, bool hover)
    {
        // .is-active's ring (box-shadow, 120ms).
        if (ring is not null && (on != ringOn || Math.Abs(ring.Opacity - (on ? 1 : 0)) > 0.001))
        {
            ringOn = on;
            if (IsLoaded)
            {
                Motion.Curve(ring, "Opacity", ring.Opacity, on ? 1 : 0, 120, Motion.Ease).Begin();
            }
            else
            {
                ring.Opacity = on ? 1 : 0;
            }
        }
        if (hover != scaled && IsLoaded)
        {
            scaled = hover;
            Motion.Scale(this, hover ? 1.08 : 1, 120);
        }
    }
}

/// <summary>
/// .toggle-switch: the pill checkbox. The knob slides 17px with
/// cubic-bezier(0.34, 1.4, 0.64, 1) over 0.2s, which overshoots, so it is
/// sampled into key frames. Focus follows the CSS: input:focus turns the
/// border accent with a 2px accent-glow ring; :focus-visible (keyboard)
/// adds the 2px accent outline 2px outside.
/// </summary>
public sealed class SwitchBox : ToggleButton
{
    private Border? knob;
    private readonly TranslateTransform slide = new();
    private Storyboard? running;

    public SwitchBox()
    {
        UseSystemFocusVisuals = false;
        Checked += (_, _) => Sync(true);
        Unchecked += (_, _) => Sync(true);
        IsEnabledChanged += (_, _) => Sync(false);
        GotFocus += (_, _) => SyncFocus();
        LostFocus += (_, _) => SyncFocus();
        Loaded += (_, _) => Sync(false);
    }

    // An <input type="checkbox">, to a screen reader as well.
    protected override Microsoft.UI.Xaml.Automation.Peers.AutomationPeer OnCreateAutomationPeer() => new AriaSwitchPeer(this);

    protected override void OnApplyTemplate()
    {
        base.OnApplyTemplate();
        knob = GetTemplateChild("Knob") as Border;
        if (knob is not null)
        {
            knob.RenderTransform = slide;
        }
        Sync(false);
        SyncFocus();
    }

    private void Sync(bool animate)
    {
        var on = IsChecked == true;
        VisualStateManager.GoToState(this, IsEnabled ? (on ? "On" : "Idle") : (on ? "OnDim" : "Dim"), animate);
        var to = on ? 17.0 : 0.0;
        running?.Stop();
        if (!animate || knob is null)
        {
            slide.X = to;
            return;
        }
        running = Motion.Curve(slide, "X", slide.X, to, 200, (0.34, 1.4, 0.64, 1));
        running.Completed += (_, _) => slide.X = to;
        running.Begin();
    }

    private void SyncFocus()
    {
        var state = FocusState switch
        {
            FocusState.Keyboard => "KeyFocus",
            FocusState.Unfocused => "NoFocus",
            _ => "PointerFocus",
        };
        VisualStateManager.GoToState(this, state, false);
    }
}

/// <summary>
/// .language-select / #dnsPresetSelect: a closed select drawn like the
/// renderer's (radius 10, chevron 12px from the end), opening a list of its
/// options. SelectionChanged is the select's change event.
/// </summary>
public sealed class SelectBox : Button
{
    private readonly List<(string Value, string Label)> options = [];
    private string? selected;
    private MenuFlyout? list;

    public SelectBox()
    {
        UseSystemFocusVisuals = false;
        Click += (_, _) => Open();
        GotFocus += (_, _) => SyncFocus();
        LostFocus += (_, _) => SyncFocus();
    }

    public event Action<string>? SelectionChanged;

    public string? SelectedValue
    {
        get => selected;
        set
        {
            selected = value;
            Content = options.FirstOrDefault(o => o.Value == value).Label ?? "";
        }
    }

    public string SelectedLabel => options.FirstOrDefault(o => o.Value == selected).Label ?? "";

    /// <summary>Whether its list of options is showing.</summary>
    public bool IsOpen => list is not null;

    /// <summary>Puts the list away, as Escape does.</summary>
    public void Close() => list?.Hide();

    // A <select>, to a screen reader: a combo box with its option as the value.
    protected override Microsoft.UI.Xaml.Automation.Peers.AutomationPeer OnCreateAutomationPeer() => new AriaSelectPeer(this);

    public void SetOptions(IEnumerable<(string Value, string Label)> items)
    {
        options.Clear();
        options.AddRange(items);
        SelectedValue = selected;
    }

    protected override void OnApplyTemplate()
    {
        base.OnApplyTemplate();
        SyncFocus();
    }

    private void Open()
    {
        var menu = new MenuFlyout { Placement = FlyoutPlacementMode.BottomEdgeAlignedLeft };
        foreach (var (value, label) in options)
        {
            var item = new ToggleMenuFlyoutItem { Text = label, IsChecked = value == selected };
            item.Click += (_, _) =>
            {
                if (value == selected)
                {
                    return;
                }
                SelectedValue = value;
                SelectionChanged?.Invoke(value);
            };
            menu.Items.Add(item);
        }
        list = menu;
        menu.Closed += (_, _) => list = null;
        menu.ShowAt(this);
    }

    private void SyncFocus()
    {
        var state = FocusState switch
        {
            FocusState.Keyboard => "KeyFocus",
            FocusState.Unfocused => "NoFocus",
            _ => "PointerFocus",
        };
        VisualStateManager.GoToState(this, state, false);
    }
}

/// <summary>
/// label.toggle-label: a title, its hint and a switch; clicking anywhere on
/// the row flips the switch, as a &lt;label&gt; wrapping the input does:
/// the switch's Checked and Unchecked say so, not its Click.
/// .is-disabled dims the whole row to 0.5.
/// </summary>
public sealed partial class ToggleRow : Grid
{
    private readonly TextBlock title = new();
    private readonly TextBlock hint = new();

    public ToggleRow()
    {
        Tag = "toggle-label";
        Background = new SolidColorBrush(Microsoft.UI.Colors.Transparent);
        ColumnSpacing = 12;
        Padding = new Thickness(0, 7, 0, 7);
        ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        var copy = new StackPanel { Tag = "toggle-copy", VerticalAlignment = VerticalAlignment.Center };
        title.Tag = "toggle-title";
        title.Style = (Style)Application.Current.Resources["ToggleTitleText"];
        hint.Tag = "toggle-hint";
        hint.Style = (Style)Application.Current.Resources["ToggleHintText"];
        copy.Children.Add(title);
        copy.Children.Add(hint);
        Children.Add(copy);
        Switch = new SwitchBox { Style = (Style)Application.Current.Resources["SwitchBoxStyle"], VerticalAlignment = VerticalAlignment.Center };
        SetColumn(Switch, 1);
        Children.Add(Switch);
        Tapped += OnTapped;
        // .toggle-label { cursor: pointer }: the whole row.
        CursorRoot.SetCursor(this, CssCursor.Pointer);
    }

    public SwitchBox Switch { get; }

    public string Title { get => title.Text; set => title.Text = value; }

    public string Hint { get => hint.Text; set => hint.Text = value; }

    /// <summary>The input's id (allowLanToggle → AllowLanToggle).</summary>
    public string SwitchName { get => Switch.Name; set => Switch.Name = value; }

    /// <summary>An id on the hint span (panicWipeHint → PanicWipeHint).</summary>
    public string HintName { get => hint.Name; set => hint.Name = value; }

    public bool IsOn { get => Switch.IsChecked == true; set => Switch.IsChecked = value; }

    /// <summary>.toggle-label.is-disabled with the input disabled.</summary>
    public bool Applies
    {
        get => Switch.IsEnabled;
        set
        {
            Switch.IsEnabled = value;
            Opacity = value ? 1 : 0.5;
            // .toggle-label.is-disabled, and its switch: cursor: default.
            CursorRoot.SetCursor(this, value ? CssCursor.Pointer : CssCursor.Default);
            CursorRoot.SetDisabledCursor(Switch, value ? CssCursor.Auto : CssCursor.Default);
        }
    }

    private void OnTapped(object sender, TappedRoutedEventArgs e)
    {
        if (e.OriginalSource is DependencyObject d && IsInside(d, Switch))
        {
            return;
        }
        if (Switch.IsEnabled)
        {
            Switch.IsChecked = Switch.IsChecked != true;
            Switch.Focus(FocusState.Pointer);
        }
    }

    internal static bool IsInside(DependencyObject d, DependencyObject ancestor)
    {
        for (var p = d; p is not null; p = VisualTreeHelper.GetParent(p))
        {
            if (p == ancestor)
            {
                return true;
            }
        }
        return false;
    }
}
