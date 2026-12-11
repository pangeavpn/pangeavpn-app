using Microsoft.UI.Input;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Controls.Primitives;
using Microsoft.UI.Xaml.Input;
using Microsoft.UI.Xaml.Media;
using Windows.Foundation;

namespace PangeaVPN.Controls;

/// <summary>The values styles.css gives `cursor`. Auto is no rule: the control's own.</summary>
public enum CssCursor
{
    Auto,
    Default,
    Pointer,
    NotAllowed,
    Wait,
    Progress,
}

/// <summary>
/// The window's content, with styles.css's `cursor` rules over it.
///
/// The general rules need no marking: `button { cursor: pointer }` is any
/// button here (the rows, chips, swatches and switches the stylesheet also
/// gives a pointer are buttons in this shell), and
/// `button:disabled { cursor: not-allowed }` any disabled one. What the
/// stylesheet says beyond those an element carries itself:
/// <c>CursorRoot.Cursor</c> for an element that is not a button
/// (label.toggle-label, .option-row) or a button in a state of its own
/// (aria-busy), <c>CursorRoot.DisabledCursor</c> for what a control shows
/// while disabled when that is not not-allowed (wait, progress). Text
/// boxes and links keep the cursors WinUI gives them.
///
/// Hit testing passes a disabled control by, so its cursor cannot be its
/// own: it is this root's, set as the pointer moves from what lies under it.
/// </summary>
public sealed class CursorRoot : Grid
{
    public static readonly DependencyProperty CursorProperty = DependencyProperty.RegisterAttached(
        "Cursor", typeof(CssCursor), typeof(CursorRoot), new PropertyMetadata(CssCursor.Auto));

    public static readonly DependencyProperty DisabledCursorProperty = DependencyProperty.RegisterAttached(
        "DisabledCursor", typeof(CssCursor), typeof(CursorRoot), new PropertyMetadata(CssCursor.Auto));

    private readonly Dictionary<CssCursor, InputCursor> shapes = [];
    private CssCursor current = CssCursor.Auto;
    private Point? last;

    public CursorRoot()
    {
        AddHandler(PointerMovedEvent, new PointerEventHandler(OnPointer), true);
        // A click changes what is under a pointer that has not moved: the
        // button it pressed goes busy, a row is taken.
        AddHandler(PointerReleasedEvent, new PointerEventHandler(OnPointer), true);
        PointerExited += (_, _) => last = null;
    }

    // To a screen reader, the layers the page has not taken away (AriaView.SetAway).
    protected override Microsoft.UI.Xaml.Automation.Peers.AutomationPeer OnCreateAutomationPeer() => new LayersPeer(this);

    public static CssCursor GetCursor(DependencyObject d) => (CssCursor)d.GetValue(CursorProperty);

    public static void SetCursor(DependencyObject d, CssCursor value) => d.SetValue(CursorProperty, value);

    public static CssCursor GetDisabledCursor(DependencyObject d) => (CssCursor)d.GetValue(DisabledCursorProperty);

    public static void SetDisabledCursor(DependencyObject d, CssCursor value) => d.SetValue(DisabledCursorProperty, value);

    private void OnPointer(object sender, PointerRoutedEventArgs e)
    {
        var point = e.GetCurrentPoint(this).Position;
        last = point;
        Apply(At(point, e.OriginalSource as UIElement));
        if (e.GetCurrentPoint(null).Properties.PointerUpdateKind == PointerUpdateKind.LeftButtonReleased)
        {
            // Once the click's handlers and the presenter's patch have run.
            DispatcherQueue.TryEnqueue(Microsoft.UI.Dispatching.DispatcherQueuePriority.Low, () =>
            {
                if (last is { } p)
                {
                    Apply(At(p, VisualTreeHelper.FindElementsInHostCoordinates(TransformToVisual(null).TransformPoint(p), this, false).FirstOrDefault()));
                }
            });
        }
    }

    private void Apply(CssCursor cursor)
    {
        if (cursor == current)
        {
            return;
        }
        current = cursor;
        if (cursor == CssCursor.Auto)
        {
            ProtectedCursor = null;
            return;
        }
        if (!shapes.TryGetValue(cursor, out var shape))
        {
            shape = shapes[cursor] = InputSystemCursor.Create(cursor switch
            {
                CssCursor.Pointer => InputSystemCursorShape.Hand,
                CssCursor.NotAllowed => InputSystemCursorShape.UniversalNo,
                CssCursor.Wait => InputSystemCursorShape.Wait,
                CssCursor.Progress => InputSystemCursorShape.AppStarting,
                _ => InputSystemCursorShape.Arrow,
            });
        }
        ProtectedCursor = shape;
    }

    /// <summary>The cursor at a point, <paramref name="hit"/> being the element that takes the pointer there.</summary>
    private CssCursor At(Point point, UIElement? hit)
    {
        if (hit is null)
        {
            return CssCursor.Auto;
        }
        var own = CssCursor.Auto;
        var path = new HashSet<DependencyObject>();
        for (DependencyObject? el = hit; el is not null; el = VisualTreeHelper.GetParent(el))
        {
            if (own == CssCursor.Auto)
            {
                if (GetCursor(el) is var cursor and not CssCursor.Auto)
                {
                    own = cursor;
                }
                else if (el is ButtonBase)
                {
                    // Nothing disabled lies over a live button.
                    return CssCursor.Pointer;
                }
            }
            path.Add(el);
            if (ReferenceEquals(el, this))
            {
                break;
            }
        }
        return PassedBy(this, point, hit, path, out _) is var passed and not CssCursor.Auto ? passed : own;
    }

    // button:disabled { cursor: not-allowed }, unless the control says otherwise.
    private static CssCursor Disabled(Control control) =>
        GetDisabledCursor(control) is var cursor and not CssCursor.Auto ? cursor
        : control is ButtonBase ? CssCursor.NotAllowed
        : CssCursor.Auto;

    /// <summary>
    /// The cursor of what is drawn at the point over the element that takes
    /// the pointer, and that hit testing passes by: a disabled control, or
    /// one that takes no pointer and says what it shows (a busy button).
    /// FindElementsInHostCoordinates leaves disabled controls out whatever
    /// it is asked to include, so this walks the tree itself, topmost
    /// first: an element's children from the last, then the element, as far
    /// as <paramref name="hit"/>, whose ancestors are <paramref name="path"/>.
    /// </summary>
    private CssCursor PassedBy(UIElement el, Point point, UIElement hit, HashSet<DependencyObject> path, out bool reached)
    {
        reached = false;
        if (!path.Contains(el))
        {
            if (el.Visibility != Visibility.Visible || el.Opacity == 0 || !Holds(el, point))
            {
                return CssCursor.Auto;
            }
            if (el is Control { IsEnabled: false } control && Disabled(control) is var disabled and not CssCursor.Auto)
            {
                return disabled;
            }
            if (!el.IsHitTestVisible)
            {
                return GetCursor(el);
            }
        }
        for (var i = VisualTreeHelper.GetChildrenCount(el) - 1; i >= 0; i--)
        {
            if (VisualTreeHelper.GetChild(el, i) is UIElement child)
            {
                var cursor = PassedBy(child, point, hit, path, out reached);
                if (cursor != CssCursor.Auto || reached)
                {
                    return cursor;
                }
            }
        }
        reached = ReferenceEquals(el, hit);
        return CssCursor.Auto;
    }

    private bool Holds(UIElement el, Point point)
    {
        var size = el.ActualSize;
        return size.X > 0 && size.Y > 0
            && el.TransformToVisual(this).TransformBounds(new Rect(0, 0, size.X, size.Y)).Contains(point);
    }
}
