using System.Runtime.CompilerServices;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Automation.Peers;
using Microsoft.UI.Xaml.Automation.Provider;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using PangeaVPN.Core;

namespace PangeaVPN.Controls;

/// <summary>
/// Tells UI Automation what an element of the presenter's tree is, on the
/// control that draws it: its name and description, its heading level, and
/// the states its automation peer reports (<see cref="AriaButtonPeer"/> and
/// the peers of the settings controls read them here). All of it is
/// <see cref="Aria"/>'s reading of the element; nothing is drawn or laid
/// out differently.
/// </summary>
internal static class AriaView
{
    private sealed class Held
    {
        public AriaProps Props = AriaProps.None;
        public bool Away;
        public bool Raw;
    }

    private static readonly ConditionalWeakTable<DependencyObject, Held> Elements = new();

    /// <summary>
    /// Speaks what a live region of the page gained (<see cref="AriaLive"/>),
    /// as a UI Automation notification from the window's content: polite
    /// text waits its turn, assertive text interrupts. Without a peer
    /// nothing is listening, and nothing is raised.
    /// </summary>
    public static void Announce(UIElement? root, AriaAnnouncement a)
    {
        if (root is null || a.Text.Length == 0 || FrameworkElementAutomationPeer.FromElement(root) is not { } peer)
        {
            return;
        }
        peer.RaiseNotificationEvent(
            AutomationNotificationKind.Other,
            a.Assertive ? AutomationNotificationProcessing.ImportantAll : AutomationNotificationProcessing.All,
            a.Text,
            "PangeaVPN.Live");
    }

    /// <summary>What the control was last told it is.</summary>
    public static AriaProps Of(DependencyObject el) => Elements.TryGetValue(el, out var held) ? held.Props : AriaProps.None;

    /// <summary>The control draws this element.</summary>
    public static void Apply(FrameworkElement el, UiNode? node) => Apply(el, Aria.Of(node));

    public static void Apply(FrameworkElement el, AriaProps props)
    {
        // An icon's peer is the image inside it, there once it has loaded.
        if (el is IconElement)
        {
            if (Descendant<Image>(el) is not { } image)
            {
                return;
            }
            el = image;
        }
        var held = Elements.GetOrCreateValue(el);
        var was = held.Props;
        // Asked on every pass: a text block's text is no part of what the
        // page says the element is.
        View(el, held, props.Hidden);
        if (was == props)
        {
            return;
        }
        held.Props = props;
        // A text block's name is its text already.
        if (el is not TextBlock)
        {
            Text(el, AutomationProperties.NameProperty, props.Name, was.Name);
            Text(el, AutomationProperties.HelpTextProperty, props.Description, was.Description);
        }
        if (props.Level != was.Level)
        {
            AutomationProperties.SetHeadingLevel(el, (AutomationHeadingLevel)props.Level);
        }
        if (IsDialog(props) != IsDialog(was))
        {
            AutomationProperties.SetIsDialog(el, IsDialog(props));
        }
        if ((props.Role == "navigation") != (was.Role == "navigation"))
        {
            AutomationProperties.SetLandmarkType(el, props.Role == "navigation" ? AutomationLandmarkType.Navigation : AutomationLandmarkType.None);
        }
        Announce(el, was, props);
    }

    /// <summary>
    /// A text block the page says nothing of has had its text written: see
    /// <see cref="View"/>.
    /// </summary>
    public static void Written(TextBlock block)
    {
        var held = Elements.GetOrCreateValue(block);
        View(block, held, held.Props.Hidden);
    }

    // What the page hides is out of the control view, and so is a text
    // block with nothing written in it (a status line before its first
    // message): room on the page and nothing to stop on. A screen reader's
    // cursor found a text with no name under the sign-in button and
    // another under the headline.
    private static void View(FrameworkElement el, Held held, bool hidden)
    {
        var raw = hidden || (el is TextBlock block && string.IsNullOrWhiteSpace(block.Text));
        if (raw == held.Raw)
        {
            return;
        }
        held.Raw = raw;
        if (raw)
        {
            AutomationProperties.SetAccessibilityView(el, AccessibilityView.Raw);
        }
        else
        {
            el.ClearValue(AutomationProperties.AccessibilityViewProperty);
        }
    }

    // Set when the page has one; cleared only where this set it before, so
    // what a view declares for an element the page says nothing of stays.
    private static void Text(FrameworkElement el, DependencyProperty property, string value, string was)
    {
        if (value.Length > 0)
        {
            el.SetValue(property, value);
        }
        else if (was.Length > 0)
        {
            el.ClearValue(property);
        }
    }

    private static bool IsDialog(AriaProps p) => p.Role is "dialog" or "alertdialog";

    // A state the peer answers from here changed: say so to whoever listens.
    private static void Announce(FrameworkElement el, AriaProps was, AriaProps now)
    {
        if (!AutomationPeer.ListenerExists(AutomationEvents.PropertyChanged)
            || FrameworkElementAutomationPeer.FromElement(el) is not { } peer
            || peer is not (AriaButtonPeer or AriaRadioPeer))
        {
            return;
        }
        if (ToggleOf(was) != ToggleOf(now) && Toggles(was) && Toggles(now))
        {
            peer.RaisePropertyChangedEvent(TogglePatternIdentifiers.ToggleStateProperty, ToggleOf(was), ToggleOf(now));
        }
        // A radio button says for itself when it is chosen.
        if (peer is not AriaButtonPeer)
        {
            return;
        }
        if (was.Expanded != now.Expanded && was.Expanded != AriaTri.Unset && now.Expanded != AriaTri.Unset)
        {
            peer.RaisePropertyChangedEvent(ExpandCollapsePatternIdentifiers.ExpandCollapseStateProperty, ExpandOf(was), ExpandOf(now));
        }
        if (IsSelected(was) != IsSelected(now) && Selects(was) && Selects(now))
        {
            peer.RaisePropertyChangedEvent(SelectionItemPatternIdentifiers.IsSelectedProperty, IsSelected(was), IsSelected(now));
        }
    }

    /// <summary>aria-pressed or aria-checked is there to report, on what is not a radio.</summary>
    public static bool Toggles(AriaProps p) => p.Role != "radio" && (p.Pressed != AriaTri.Unset || p.Checked != AriaTri.Unset);

    public static ToggleState ToggleOf(AriaProps p) => (p.Pressed != AriaTri.Unset ? p.Pressed : p.Checked) switch
    {
        AriaTri.True => ToggleState.On,
        AriaTri.Mixed => ToggleState.Indeterminate,
        _ => ToggleState.Off,
    };

    /// <summary>
    /// One of a set that is chosen or not: a role="radio" row by its
    /// aria-checked, anything else by aria-selected or aria-current.
    /// </summary>
    public static bool Selects(AriaProps p) => (p.Role == "radio" ? p.Checked : p.Selected) != AriaTri.Unset;

    public static bool IsSelected(AriaProps p) => (p.Role == "radio" ? p.Checked : p.Selected) == AriaTri.True;

    public static ExpandCollapseState ExpandOf(AriaProps p) =>
        p.Expanded == AriaTri.True ? ExpandCollapseState.Expanded : ExpandCollapseState.Collapsed;

    /// <summary>The control type UI Automation has for a role; null leaves the control's own.</summary>
    public static AutomationControlType? ControlType(AriaProps p) => p.Role switch
    {
        // Core-AAM: a switch is a button with the toggle pattern.
        "button" or "switch" => AutomationControlType.Button,
        "checkbox" => AutomationControlType.CheckBox,
        "radio" => AutomationControlType.RadioButton,
        "link" => AutomationControlType.Hyperlink,
        "combobox" => AutomationControlType.ComboBox,
        _ => null,
    };

    // ── Layers ─────────────────────────────────────────────────

    /// <summary>
    /// The layer (a child of the window's <see cref="CursorRoot"/>) is, or
    /// is no longer, taken from a screen reader: the page has it hidden,
    /// inert under an overlay, or aria-hidden, while the shell still draws
    /// it underneath.
    /// </summary>
    public static void SetAway(FrameworkElement layer, bool away)
    {
        var held = Elements.GetOrCreateValue(layer);
        if (held.Away == away)
        {
            return;
        }
        held.Away = away;
        if (layer.Parent is CursorRoot root && AutomationPeer.ListenerExists(AutomationEvents.StructureChanged)
            && FrameworkElementAutomationPeer.FromElement(root) is { } peer)
        {
            peer.RaiseStructureChangedEvent(AutomationStructureChangeType.ChildrenInvalidated, peer);
        }
    }

    /// <summary>Whether el is in a layer of root that is away.</summary>
    public static bool IsAway(DependencyObject el, DependencyObject root)
    {
        for (var p = el; p is not null && p != root; p = VisualTreeHelper.GetParent(p))
        {
            if (Elements.TryGetValue(p, out var held) && held.Away)
            {
                return true;
            }
        }
        return false;
    }

    private static T? Descendant<T>(DependencyObject root)
        where T : DependencyObject
    {
        for (var i = 0; i < VisualTreeHelper.GetChildrenCount(root); i++)
        {
            var child = VisualTreeHelper.GetChild(root, i);
            if ((child as T ?? Descendant<T>(child)) is { } hit)
            {
                return hit;
            }
        }
        return null;
    }
}

/// <summary>
/// A button of the page whose element says more than a button can: a state
/// (aria-pressed, aria-checked, aria-expanded, aria-current), another role
/// (a link, a role="radio" row), or content that is the button's own name
/// and nothing to read apart from it. It looks and acts as the Button it is;
/// only its automation peer differs.
/// </summary>
public partial class AriaButton : Button
{
    protected override AutomationPeer OnCreateAutomationPeer() => new AriaButtonPeer(this);
}

/// <summary>
/// The peer of a button drawn for an element: the control type of the
/// element's role, the toggle, expand/collapse and selection patterns where
/// the element has the state, and no children, as a button's content is
/// its name (ARIA's "children presentational"). Acting through a pattern is
/// a press of the button, which the presenter answers.
/// </summary>
public sealed partial class AriaButtonPeer(Button owner)
    : ButtonAutomationPeer(owner), IToggleProvider, IExpandCollapseProvider, ISelectionItemProvider
{
    private AriaProps Props => AriaView.Of(Owner);

    protected override AutomationControlType GetAutomationControlTypeCore() =>
        AriaView.ControlType(Props) ?? base.GetAutomationControlTypeCore();

    protected override object GetPatternCore(PatternInterface pattern) => pattern switch
    {
        PatternInterface.Toggle when AriaView.Toggles(Props) => this,
        PatternInterface.ExpandCollapse when Props.Expanded != AriaTri.Unset => this,
        PatternInterface.SelectionItem when AriaView.Selects(Props) => this,
        _ => base.GetPatternCore(pattern),
    };

    protected override IList<AutomationPeer> GetChildrenCore() => [];

    public ToggleState ToggleState => AriaView.ToggleOf(Props);

    public void Toggle() => Invoke();

    public ExpandCollapseState ExpandCollapseState => AriaView.ExpandOf(Props);

    public void Expand()
    {
        if (Props.Expanded != AriaTri.True)
        {
            Invoke();
        }
    }

    public void Collapse()
    {
        if (Props.Expanded == AriaTri.True)
        {
            Invoke();
        }
    }

    public bool IsSelected => AriaView.IsSelected(Props);

    public IRawElementProviderSimple SelectionContainer => null!;

    public void AddToSelection() => Select();

    public void RemoveFromSelection()
    {
    }

    public void Select()
    {
        if (!IsSelected)
        {
            Invoke();
        }
    }
}

/// <summary>
/// The peer of a <see cref="StateRadio"/>: a radio button where the element
/// is a role="radio" row, and otherwise the button the page has, which
/// reports aria-pressed through the toggle pattern (an accent swatch) or
/// stays the selected one of its set (the settings rail's aria-current).
/// </summary>
public sealed partial class AriaRadioPeer(RadioButton owner) : RadioButtonAutomationPeer(owner)
{
    private AriaProps Props => AriaView.Of(Owner);

    protected override AutomationControlType GetAutomationControlTypeCore() =>
        AriaView.ControlType(Props) ?? base.GetAutomationControlTypeCore();

    protected override object GetPatternCore(PatternInterface pattern)
    {
        if (Props.Pressed != AriaTri.Unset)
        {
            // The radio's own checked state is the element's aria-pressed.
            if (pattern == PatternInterface.Toggle)
            {
                return this;
            }
            if (pattern == PatternInterface.SelectionItem)
            {
                return null!;
            }
        }
        return base.GetPatternCore(pattern);
    }

    protected override IList<AutomationPeer> GetChildrenCore() => [];
}

/// <summary>
/// The peer of a <see cref="SwitchBox"/>: the checkbox the page's
/// .toggle-switch is, with the toggle pattern the toggle button has.
/// </summary>
public sealed partial class AriaSwitchPeer(SwitchBox owner) : ToggleButtonAutomationPeer(owner)
{
    protected override AutomationControlType GetAutomationControlTypeCore() =>
        AriaView.ControlType(AriaView.Of(Owner)) ?? base.GetAutomationControlTypeCore();
}

/// <summary>
/// The peer of a <see cref="SelectBox"/>: the combo box a &lt;select&gt; is,
/// named by its label, with the chosen option as its value and the list it
/// opens as expand/collapse.
/// </summary>
public sealed partial class AriaSelectPeer(SelectBox owner) : ButtonAutomationPeer(owner), IValueProvider, IExpandCollapseProvider
{
    private SelectBox Select => (SelectBox)Owner;

    protected override AutomationControlType GetAutomationControlTypeCore() =>
        AriaView.ControlType(AriaView.Of(Owner)) ?? base.GetAutomationControlTypeCore();

    protected override object GetPatternCore(PatternInterface pattern) => pattern switch
    {
        PatternInterface.Value or PatternInterface.ExpandCollapse => this,
        _ => base.GetPatternCore(pattern),
    };

    protected override IList<AutomationPeer> GetChildrenCore() => [];

    public bool IsReadOnly => true;

    public string Value => Select.SelectedLabel;

    // Chosen from the list it opens, as in the page.
    public void SetValue(string value) => throw new InvalidOperationException();

    public ExpandCollapseState ExpandCollapseState => Select.IsOpen ? ExpandCollapseState.Expanded : ExpandCollapseState.Collapsed;

    public void Expand()
    {
        if (!Select.IsOpen)
        {
            Invoke();
        }
    }

    public void Collapse() => Select.Close();
}

/// <summary>
/// The peer of the window's content: its layers, less the ones the page
/// has taken from a screen reader (<see cref="AriaView.SetAway"/>). It is
/// not an element to stop on itself.
/// </summary>
public sealed partial class LayersPeer(CursorRoot owner) : FrameworkElementAutomationPeer(owner)
{
    protected override bool IsControlElementCore() => false;

    protected override bool IsContentElementCore() => false;

    protected override IList<AutomationPeer> GetChildrenCore()
    {
        var all = base.GetChildrenCore();
        return all is null
            ? []
            : all.Where(p => !(p is FrameworkElementAutomationPeer { Owner: { } el } && AriaView.IsAway(el, Owner))).ToList();
    }
}
