namespace PangeaVPN.Core;

/// <summary>
/// What a live region gained: text a screen reader speaks without the
/// focus moving. Assertive is aria-live="assertive" (and role="alert"),
/// which interrupts; the rest wait their turn.
/// </summary>
public readonly record struct AriaAnnouncement(string Text, bool Assertive);

/// <summary>
/// Follows the document's live regions (aria-live, and the roles that imply
/// it: status, log, alert) from one patch to the next and reports the text
/// each gained, as a browser does for the default aria-relevant ("additions
/// text"): an element whose text is new or changed is announced, one that
/// emptied or left is not, nor is one drawn again with the words it had.
/// The same rules as the GTK shell's internal/a11y (live.go) and the macOS
/// shell's LiveRegions.
/// </summary>
public sealed class AriaLive
{
    private enum Politeness : byte
    {
        Off,
        Polite,
        Assertive,
    }

    // Each region's content when last seen: its text-bearing elements by nid.
    private Dictionary<long, Dictionary<long, string>> regions = [];
    private bool primed;

    private static Politeness PolitenessOf(UiNode n)
    {
        switch (n.Attr("aria-live"))
        {
            case "polite":
                return Politeness.Polite;
            case "assertive":
                return Politeness.Assertive;
            case "off":
                return Politeness.Off;
        }
        if (n.Attr("role") is { Length: > 0 } role)
        {
            foreach (var name in role.ToLowerInvariant().Split((char[]?)null, StringSplitOptions.RemoveEmptyEntries))
            {
                switch (name)
                {
                    case "alert":
                        return Politeness.Assertive;
                    case "status" or "log":
                        return Politeness.Polite;
                }
            }
        }
        return Politeness.Off;
    }

    // An element assistive technology does not see: not rendered, or aria-hidden.
    private static bool Unrendered(UiNode n) =>
        n.Hidden || n.Css("display") == "none" || n.Attr("aria-hidden") == "true";

    // A region's text-bearing elements in document order: each element with
    // text of its own, whole, and each labelled one (an icon with an
    // aria-label) as its label. A live region inside is its own.
    private static List<(long Nid, string Text)> Segments(UiNode region)
    {
        var list = new List<(long, string)>();
        if (!Own(list, region))
        {
            Visit(region);
        }
        return list;

        void Visit(UiNode n)
        {
            foreach (var c in n.Children)
            {
                if (c.IsText || c.Tag is "input" or "select" or "textarea" or "svg")
                {
                    continue;
                }
                if (Unrendered(c) || PolitenessOf(c) != Politeness.Off)
                {
                    continue;
                }
                if (Aria.Collapse(c.Attr("aria-label")) is { Length: > 0 } label)
                {
                    list.Add((c.Nid, label));
                    continue;
                }
                if (!Own(list, c))
                {
                    Visit(c);
                }
            }
        }
    }

    // Adds n as a segment when it has text of its own (a text node child
    // that is not blank), and reports whether it has.
    private static bool Own(List<(long, string)> list, UiNode n)
    {
        foreach (var c in n.Children)
        {
            if (c.IsText && !string.IsNullOrWhiteSpace(c.Text))
            {
                if (Aria.Text(n) is { Length: > 0 } text)
                {
                    list.Add((n.Nid, text));
                }
                return true;
            }
        }
        return false;
    }

    /// <summary>
    /// Takes the document after a snapshot or patch is drawn and returns
    /// what to announce, in document order. The first call announces
    /// nothing: it is the page as loaded. Nor does a region that came into
    /// view because something around it did (a dialog opening): only its
    /// own content changing, or the region itself being revealed, speaks.
    /// </summary>
    public IReadOnlyList<AriaAnnouncement> Update(UiDocument? d)
    {
        var next = new Dictionary<long, Dictionary<long, string>>();
        var result = new List<AriaAnnouncement>();
        var quiet = !primed;
        if (d?.Root is { } root)
        {
            Walk(root, false);
        }
        regions = next;
        primed = true;
        return result;

        void Walk(UiNode n, bool covered)
        {
            var hidden = Unrendered(n);
            var politeness = PolitenessOf(n);
            if (politeness != Politeness.Off)
            {
                var cur = new Dictionary<long, string>();
                var changed = new List<string>();
                if (!hidden)
                {
                    regions.TryGetValue(n.Nid, out var prev);
                    var segments = Segments(n);
                    // Text the region already held under an element that is
                    // gone: the same words drawn again (innerHTML set anew)
                    // are not news.
                    var gone = new Dictionary<string, int>();
                    if (prev is not null)
                    {
                        foreach (var text in prev.Values)
                        {
                            gone[text] = gone.GetValueOrDefault(text) + 1;
                        }
                    }
                    bool Same((long Nid, string Text) s) => prev is not null && prev.TryGetValue(s.Nid, out var was) && was == s.Text;
                    foreach (var s in segments)
                    {
                        cur[s.Nid] = s.Text;
                        if (Same(s))
                        {
                            gone[s.Text]--;
                        }
                    }
                    foreach (var s in segments)
                    {
                        if (Same(s))
                        {
                            continue;
                        }
                        if (gone.GetValueOrDefault(s.Text) > 0)
                        {
                            gone[s.Text]--;
                            continue;
                        }
                        changed.Add(s.Text);
                    }
                }
                // A hidden region is remembered empty, so what it holds
                // when it is revealed is new; one under something hidden is
                // remembered as it is, so opening what covers it says
                // nothing.
                next[n.Nid] = cur;
                if (changed.Count > 0 && !covered && !quiet)
                {
                    result.Add(new AriaAnnouncement(string.Join(' ', changed), politeness == Politeness.Assertive));
                }
            }
            foreach (var c in n.Elements)
            {
                Walk(c, covered || hidden);
            }
        }
    }
}
