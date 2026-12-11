using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Controls.Primitives;

namespace PangeaVPN.Core;

/// <summary>
/// What a view built from the presenter's tree does with it: sends the
/// user's input to the element a control stands for, and records which
/// control that is, so the presenter's focus and select requests reach
/// elements that have no id.
/// </summary>
public sealed class UiActions(UiSession session)
{
    private readonly Dictionary<long, WeakReference<Control>> controls = [];

    public UiDocument Document => session.Document;

    public void Click(UiNode node) => session.Click(node);

    /// <summary>The control now stands for this element.</summary>
    public void Bind(UiNode node, Control control) => controls[node.Nid] = new WeakReference<Control>(control);

    public Control? ControlOf(long nid) =>
        controls.TryGetValue(nid, out var weak) && weak.TryGetTarget(out var c) ? c : null;

    /// <summary>
    /// A text box for an input element: its text is the element's value
    /// and its accessible name the element's, typing goes back as input
    /// events and focus as a focus event.
    /// </summary>
    public void BindField(UiNode node, TextBox box)
    {
        var nid = node.Nid;
        Bind(node, box);
        Controls.AriaView.Apply(box, node);
        box.Text = node.Value ?? "";
        box.TextChanged += (_, _) =>
        {
            if (session.Document.ByNid(nid) is { } n && n.Value != box.Text)
            {
                session.Input(n, box.Text, box.SelectionStart);
            }
        };
        box.GotFocus += (_, _) => session.Focus(session.Document.ByNid(nid));
    }

    /// <summary>A button for a button element: its click goes back, its state, title and accessible name are the element's.</summary>
    public void BindButton(UiNode node, ButtonBase button)
    {
        var nid = node.Nid;
        Bind(node, button);
        Controls.AriaView.Apply(button, node);
        button.IsEnabled = !node.Disabled;
        button.Visibility = node.Hidden ? Visibility.Collapsed : Visibility.Visible;
        if (node.Attr("title") is { Length: > 0 } title)
        {
            ToolTipService.SetToolTip(button, title);
        }
        button.Click += (_, _) =>
        {
            if (session.Document.ByNid(nid) is { } n)
            {
                session.Click(n);
            }
        };
    }
}
