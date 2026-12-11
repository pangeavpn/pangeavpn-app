using System.Runtime.CompilerServices;
using System.Text;

namespace PangeaVPN.Core;

/// <summary>An ARIA state that may be absent: aria-pressed, aria-checked, aria-expanded, aria-selected.</summary>
public enum AriaTri : byte
{
    Unset,
    False,
    True,
    Mixed,
}

/// <summary>
/// One element as a screen reader is to meet it: what Chromium computed
/// from the page for the same element. Compared by value, so a view can
/// tell whether anything changed.
/// </summary>
public sealed record AriaProps
{
    public static readonly AriaProps None = new();

    /// <summary>The ARIA role: the role attribute's, or the one HTML gives the tag. Empty for a plain box.</summary>
    public string Role { get; init; } = "";

    /// <summary>A heading's level (h1 to h6, or aria-level); 0 otherwise.</summary>
    public int Level { get; init; }

    /// <summary>
    /// The accessible name: aria-labelledby's text, aria-label, a form
    /// control's &lt;label&gt; then its placeholder, the content's text for
    /// a role named from it, and the title last.
    /// </summary>
    public string Name { get; init; } = "";

    /// <summary>The description: aria-describedby's text, else the title where that is not the name.</summary>
    public string Description { get; init; } = "";

    public AriaTri Pressed { get; init; }

    /// <summary>A checkbox's or radio's own state, else aria-checked.</summary>
    public AriaTri Checked { get; init; }

    public AriaTri Expanded { get; init; }

    /// <summary>aria-selected, or aria-current: the one of its like that is chosen.</summary>
    public AriaTri Selected { get; init; }

    /// <summary>aria-hidden="true" on it or on what it is in, role="presentation" or "none", or inside an image: not presented.</summary>
    public bool Hidden => Role == Aria.Presentation;
}

/// <summary>
/// Reads what the presenter's tree says to assistive technology: the role,
/// the aria-* attributes and the labels index.html and the presenter keep
/// (already in the user's language: data-i18n-aria-label and
/// data-i18n-title are applied there), by the rules Chromium read the page
/// with. The same rules as the GTK shell's internal/a11y and the macOS
/// shell's DomAccessibility; a view only says which element it draws, and
/// holds no accessible text of its own.
/// </summary>
public static class Aria
{
    public const string Presentation = "presentation";

    // The role attribute's values a shell can honour.
    private static readonly HashSet<string> Roles =
    [
        "alert", "alertdialog", "article", "button", "checkbox", "combobox", "dialog", "form", "group", "heading",
        "img", "link", "list", "listbox", "listitem", "log", "main", "menu", "menuitem", "menuitemcheckbox",
        "menuitemradio", "navigation", "none", "note", "option", "presentation", "radio", "radiogroup", "region",
        "search", "searchbox", "separator", "status", "switch", "tab", "tablist", "tabpanel", "textbox", "timer",
        "toolbar", "tooltip",
    ];

    // The roles ARIA names from their text content.
    private static readonly HashSet<string> NameFromContent =
    [
        "button", "checkbox", "heading", "link", "radio", "menuitem", "menuitemcheckbox", "menuitemradio",
        "option", "switch", "tab", "tooltip",
    ];

    // The tags that run on within a word or sentence; any other element's
    // text stands apart from its siblings', as a box of its own does.
    private static readonly HashSet<string> Phrasing =
        ["strong", "b", "em", "i", "a", "code", "kbd", "small", "u", "s", "sub", "sup"];

    // A container the author named (<div aria-label>): the renderer exposed
    // the name, and a nameless generic box cannot carry one.
    private static readonly HashSet<string> GroupTags = ["div", "ul", "ol", "form", "fieldset", "aside", "header", "footer"];

    /// <summary>Reads an element. A missing or text node has no properties.</summary>
    public static AriaProps Of(UiNode? n)
    {
        if (n is null || n.IsText)
        {
            return AriaProps.None;
        }
        var role = RoleOf(n);
        if (role == Presentation)
        {
            // Nothing else of it is presented.
            return new AriaProps { Role = role };
        }
        var name = NameOf(n, role);
        if (role.Length == 0 && name.Length > 0 && (n.Attr("aria-label") is { Length: > 0 } || n.Attr("aria-labelledby") is { Length: > 0 }))
        {
            role = n.Tag == "section" ? "region" : GroupTags.Contains(n.Tag) ? "group" : role;
        }
        var description = n.Attr("aria-describedby") is { Length: > 0 } ids ? RefText(n, ids) : "";
        if (description.Length == 0 && Collapse(n.Attr("title")) is { Length: > 0 } title && title != name)
        {
            description = title;
        }
        return new AriaProps
        {
            Role = role,
            Level = role == "heading" ? HeadingLevel(n) : 0,
            Name = name,
            Description = description,
            Pressed = Tri(n, "aria-pressed", true),
            Checked = n.Checked is { } on ? (on ? AriaTri.True : AriaTri.False) : Tri(n, "aria-checked", true),
            Expanded = Tri(n, "aria-expanded", false),
            Selected = Tri(n, "aria-selected", false) is var selected and not AriaTri.Unset ? selected : Current(n),
        };
    }

    /// <summary>
    /// What takes an element, and all under it, away from a screen reader
    /// while it may still be drawn: [hidden], inert (an overlay is over
    /// it) and aria-hidden="true".
    /// </summary>
    public static bool Away(UiNode? n) =>
        n is not null && (n.Hidden || n.Attrs.ContainsKey("inert") || n.Attr("aria-hidden") == "true");

    private static AriaTri Tri(UiNode n, string attr, bool mixed) => n.Attr(attr) switch
    {
        "true" => AriaTri.True,
        "false" => AriaTri.False,
        "mixed" when mixed => AriaTri.Mixed,
        _ => AriaTri.Unset,
    };

    // aria-current: any value but "false" marks the current one of a set.
    private static AriaTri Current(UiNode n) => n.Attr("aria-current") switch
    {
        null => AriaTri.Unset,
        "" or "false" => AriaTri.False,
        _ => AriaTri.True,
    };

    // The first role the role attribute names that is one.
    private static string? ExplicitRole(UiNode n)
    {
        if (n.Attr("role") is not { Length: > 0 } attr)
        {
            return null;
        }
        foreach (var name in attr.ToLowerInvariant().Split(' ', StringSplitOptions.RemoveEmptyEntries))
        {
            if (Roles.Contains(name))
            {
                return name == "none" ? Presentation : name;
            }
        }
        return null;
    }

    // aria-hidden first, then the role attribute, then what HTML gives the
    // tag. What an image holds is the image's (ARIA's "children
    // presentational").
    private static string RoleOf(UiNode n)
    {
        if (n.Attr("aria-hidden") == "true")
        {
            return Presentation;
        }
        // The shell draws an element's descendants as controls of their
        // own, so each one answers for what it is inside.
        for (var a = n.Parent; a is not null; a = a.Parent)
        {
            if (a.Attr("aria-hidden") == "true" || ExplicitRole(a) == "img")
            {
                return Presentation;
            }
        }
        if (ExplicitRole(n) is { } role)
        {
            return role;
        }
        return n.Tag switch
        {
            "button" => "button",
            "input" => n.Attr("type") switch { "checkbox" => "checkbox", "radio" => "radio", _ => "textbox" },
            "textarea" => "textbox",
            "select" => "combobox",
            "a" when n.Attrs.ContainsKey("href") => "link",
            "nav" => "navigation",
            "h1" or "h2" or "h3" or "h4" or "h5" or "h6" => "heading",
            _ => "",
        };
    }

    private static int HeadingLevel(UiNode n)
    {
        if (n.Attr("aria-level") is { Length: 1 } v && v[0] is >= '1' and <= '9')
        {
            return v[0] - '0';
        }
        // ARIA's default for a heading with no level is 2.
        return n.Tag is { Length: 2 } t && t[0] == 'h' && t[1] is >= '1' and <= '6' ? t[1] - '0' : 2;
    }

    // The accessible name computation's order.
    private static string NameOf(UiNode n, string role)
    {
        if (n.Attr("aria-labelledby") is { Length: > 0 } ids && RefText(n, ids) is { Length: > 0 } referenced)
        {
            return referenced;
        }
        if (Collapse(n.Attr("aria-label")) is { Length: > 0 } label)
        {
            return label;
        }
        if (n.Tag is "input" or "select" or "textarea")
        {
            if (ControlLabel(n) is { Length: > 0 } own)
            {
                return own;
            }
            if (Collapse(n.Attr("placeholder")) is { Length: > 0 } placeholder)
            {
                return placeholder;
            }
        }
        else if (NameFromContent.Contains(role) && Text(n) is { Length: > 0 } text)
        {
            return text;
        }
        return Collapse(n.Attr("title"));
    }

    // The text of the elements an id list refers to (aria-labelledby,
    // aria-describedby), in the list's order. A referenced element counts
    // even when it is hidden itself, as the name computation has it.
    private static string RefText(UiNode n, string ids)
    {
        var parts = new List<string>();
        foreach (var id in ids.Split(' ', StringSplitOptions.RemoveEmptyEntries))
        {
            if (n.Doc?[id] is not { } target)
            {
                continue;
            }
            var s = Collapse(target.Attr("aria-label"));
            if (s.Length == 0)
            {
                s = Text(target);
            }
            if (s.Length > 0)
            {
                parts.Add(s);
            }
        }
        return string.Join(' ', parts);
    }

    // The document's <label for> elements by the id they name, for one revision.
    private sealed class Labels
    {
        public long Rev = -1;
        public Dictionary<string, List<UiNode>> For = [];
    }

    private static readonly ConditionalWeakTable<UiDocument, Labels> LabelCache = new();

    // A form control's HTML label: every <label for> naming it, else the <label> it sits in.
    private static string ControlLabel(UiNode n)
    {
        if (n.Id is { Length: > 0 } id && n.Doc is { } doc)
        {
            var labels = LabelCache.GetOrCreateValue(doc);
            if (labels.Rev != doc.Rev)
            {
                labels.Rev = doc.Rev;
                labels.For = [];
                foreach (var l in doc.Root?.FindAll(x => x.Tag == "label" && x.Attrs.ContainsKey("for")) ?? [])
                {
                    var target = l.Attr("for")!;
                    if (!labels.For.TryGetValue(target, out var list))
                    {
                        labels.For[target] = list = [];
                    }
                    list.Add(l);
                }
            }
            if (labels.For.TryGetValue(id, out var named))
            {
                var joined = string.Join(' ', named.Select(Text).Where(s => s.Length > 0));
                if (joined.Length > 0)
                {
                    return joined;
                }
            }
        }
        for (var p = n.Parent; p is not null; p = p.Parent)
        {
            if (p.Tag == "label")
            {
                return Text(p);
            }
        }
        return "";
    }

    /// <summary>
    /// An element's text as assistive technology has it: white space
    /// collapsed, without what is not rendered (hidden, display: none), is
    /// aria-hidden, a drawing or a form control; a descendant with an
    /// aria-label stands as its label.
    /// </summary>
    public static string Text(UiNode n)
    {
        var sb = new StringBuilder();
        Append(sb, n);
        return Collapse(sb.ToString());

        static void Append(StringBuilder sb, UiNode n)
        {
            foreach (var c in n.Children)
            {
                if (c.IsText)
                {
                    sb.Append(c.Text);
                    continue;
                }
                if (c.Hidden || c.Css("display") == "none" || c.Attr("aria-hidden") == "true"
                    || c.Tag is "input" or "select" or "textarea" or "svg")
                {
                    continue;
                }
                if (c.Tag == "br")
                {
                    sb.Append(' ');
                    continue;
                }
                var apart = !Phrasing.Contains(c.Tag);
                if (apart)
                {
                    sb.Append(' ');
                }
                if (Collapse(c.Attr("aria-label")) is { Length: > 0 } label)
                {
                    sb.Append(label);
                }
                else
                {
                    Append(sb, c);
                }
                if (apart)
                {
                    sb.Append(' ');
                }
            }
        }
    }

    // Runs of white space as one space, none at the ends, as a page's text is read.
    internal static string Collapse(string? s) =>
        string.IsNullOrEmpty(s) ? "" : string.Join(' ', s.Split((char[]?)null, StringSplitOptions.RemoveEmptyEntries));
}
