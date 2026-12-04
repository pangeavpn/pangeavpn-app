using System.Text;
using System.Text.Json;

namespace PangeaVPN.Core;

/// <summary>
/// One element or text node of the presenter's tree (desktopcore/ui), as
/// dom.NodeJSON sends it. Text nodes have tag "#text".
/// </summary>
public sealed class UiNode
{
    public long Nid { get; init; }
    public string Key { get; init; } = "";
    public string Tag { get; init; } = "";
    public string? Text { get; init; }
    public string? Id { get; init; }
    public IReadOnlySet<string> Classes { get; init; } = new HashSet<string>();
    public IReadOnlyDictionary<string, string> Attrs { get; init; } = new Dictionary<string, string>();
    public IReadOnlyDictionary<string, string> Style { get; init; } = new Dictionary<string, string>();
    public bool Hidden { get; init; }
    public bool Disabled { get; init; }
    public string? Value { get; init; }
    public bool? Checked { get; init; }
    public string? Svg { get; init; }
    public IReadOnlyList<long> ChildNids { get; init; } = [];

    internal UiDocument? Doc { get; set; }

    public bool IsText => Tag == "#text";

    public bool Has(string cls) => Classes.Contains(cls);

    public string? Attr(string name) => Attrs.TryGetValue(name, out var v) ? v : null;

    public string? Css(string prop) => Style.TryGetValue(prop, out var v) ? v : null;

    public UiNode? Parent => Doc?.ParentOf(Nid);

    public IEnumerable<UiNode> Children
    {
        get
        {
            if (Doc is null)
            {
                yield break;
            }
            foreach (var nid in ChildNids)
            {
                if (Doc.ByNid(nid) is { } c)
                {
                    yield return c;
                }
            }
        }
    }

    public IEnumerable<UiNode> Elements => Children.Where(c => !c.IsText);

    /// <summary>An &lt;svg&gt; element as standalone markup (its viewBox and inner markup).</summary>
    public string? SvgMarkup =>
        Svg is null ? null : $"<svg viewBox=\"{System.Security.SecurityElement.Escape(Attr("viewBox") ?? "0 0 24 24")}\">{Svg}</svg>";

    /// <summary>Node.textContent: every descendant text node, in order.</summary>
    public string TextContent
    {
        get
        {
            if (IsText)
            {
                return Text ?? "";
            }
            var sb = new StringBuilder();
            Append(this, sb);
            return sb.ToString();

            static void Append(UiNode n, StringBuilder sb)
            {
                foreach (var c in n.Children)
                {
                    if (c.IsText)
                    {
                        sb.Append(c.Text);
                    }
                    else
                    {
                        Append(c, sb);
                    }
                }
            }
        }
    }

    /// <summary>True when this node or an ancestor carries the hidden attribute.</summary>
    public bool HiddenInTree
    {
        get
        {
            for (var n = this; n is not null; n = n.Parent)
            {
                if (n.Hidden)
                {
                    return true;
                }
            }
            return false;
        }
    }

    /// <summary>The first descendant element matching the predicate, depth first.</summary>
    public UiNode? Find(Func<UiNode, bool> match)
    {
        foreach (var c in Elements)
        {
            if (match(c))
            {
                return c;
            }
            if (c.Find(match) is { } hit)
            {
                return hit;
            }
        }
        return null;
    }

    /// <summary>querySelector(".cls") under this node.</summary>
    public UiNode? FindClass(string cls) => Find(n => n.Has(cls));

    /// <summary>
    /// What a view drawn from this subtree depends on, as one string: tags,
    /// classes, attributes, hidden, disabled, checked and text, in order.
    /// Field values are left out so typing does not count as a change.
    /// </summary>
    public string Signature()
    {
        var sb = new StringBuilder();
        Write(this, sb);
        return sb.ToString();

        static void Write(UiNode n, StringBuilder sb)
        {
            if (n.IsText)
            {
                sb.Append('"').Append(n.Text).Append('"');
                return;
            }
            sb.Append('<').Append(n.Tag).Append(' ').Append(n.Key);
            foreach (var c in n.Classes.Order())
            {
                sb.Append('.').Append(c);
            }
            foreach (var (k, v) in n.Attrs.OrderBy(kv => kv.Key, StringComparer.Ordinal))
            {
                sb.Append(' ').Append(k).Append('=').Append(v);
            }
            foreach (var (k, v) in n.Style.OrderBy(kv => kv.Key, StringComparer.Ordinal))
            {
                sb.Append(' ').Append(k).Append(':').Append(v);
            }
            sb.Append(n.Hidden ? " H" : "").Append(n.Disabled ? " D" : "").Append(n.Checked switch { true => " C", false => " c", _ => "" });
            foreach (var c in n.Children)
            {
                Write(c, sb);
            }
            sb.Append('>');
        }
    }

    /// <summary>Every descendant element matching the predicate, in document order.</summary>
    public IEnumerable<UiNode> FindAll(Func<UiNode, bool> match)
    {
        foreach (var c in Elements)
        {
            if (match(c))
            {
                yield return c;
            }
            foreach (var d in c.FindAll(match))
            {
                yield return d;
            }
        }
    }

    internal static UiNode Parse(JsonElement j)
    {
        static Dictionary<string, string> Map(JsonElement j, string name)
        {
            var d = new Dictionary<string, string>();
            if (j.TryGetProperty(name, out var m) && m.ValueKind == JsonValueKind.Object)
            {
                foreach (var p in m.EnumerateObject())
                {
                    d[p.Name] = p.Value.GetString() ?? "";
                }
            }
            return d;
        }
        static string? Str(JsonElement j, string name) =>
            j.TryGetProperty(name, out var v) && v.ValueKind == JsonValueKind.String ? v.GetString() : null;

        var classes = new HashSet<string>();
        if (j.TryGetProperty("classes", out var cl) && cl.ValueKind == JsonValueKind.Array)
        {
            foreach (var c in cl.EnumerateArray())
            {
                classes.Add(c.GetString() ?? "");
            }
        }
        var children = new List<long>();
        if (j.TryGetProperty("children", out var ch) && ch.ValueKind == JsonValueKind.Array)
        {
            foreach (var c in ch.EnumerateArray())
            {
                children.Add(c.GetInt64());
            }
        }
        return new UiNode
        {
            Nid = j.GetProperty("nid").GetInt64(),
            Key = Str(j, "key") ?? "",
            Tag = Str(j, "tag") ?? "",
            Text = Str(j, "text"),
            Id = Str(j, "id"),
            Classes = classes,
            Attrs = Map(j, "attrs"),
            Style = Map(j, "style"),
            Hidden = j.TryGetProperty("hidden", out var h) && h.GetBoolean(),
            Disabled = j.TryGetProperty("disabled", out var di) && di.GetBoolean(),
            Value = Str(j, "value"),
            Checked = j.TryGetProperty("checked", out var ck) && ck.ValueKind is JsonValueKind.True or JsonValueKind.False ? ck.GetBoolean() : null,
            Svg = Str(j, "svg"),
            ChildNids = children,
        };
    }
}

/// <summary>A shell request from the presenter (dom.Request): focus, select, scroll, clipboard…</summary>
public sealed record UiRequest(string Kind, long Nid, string? Key, JsonElement Data);

/// <summary>What one patch changed, for views that refresh selectively.</summary>
public sealed record UiChange(IReadOnlyCollection<UiNode> Nodes, IReadOnlyCollection<long> Removed, IReadOnlyList<UiRequest> Requests);

/// <summary>
/// The shell's copy of the presenter's element tree. Snapshots replace it;
/// patches carry changed nodes in full and the nids that left.
/// </summary>
public sealed class UiDocument
{
    private readonly Dictionary<long, UiNode> nodes = [];
    private readonly Dictionary<long, long> parents = [];
    private readonly Dictionary<string, long> ids = [];

    public long Rev { get; private set; }
    public long RootNid { get; private set; }

    public UiNode? Root => ByNid(RootNid);

    public UiNode? ByNid(long nid) => nodes.TryGetValue(nid, out var n) ? n : null;

    /// <summary>document.getElementById.</summary>
    public UiNode? this[string id] => ids.TryGetValue(id, out var nid) ? ByNid(nid) : null;

    public UiNode? ParentOf(long nid) => parents.TryGetValue(nid, out var p) ? ByNid(p) : null;

    /// <summary>The &lt;body&gt; element, which carries the theme and platform classes.</summary>
    public UiNode? Body => Root?.Elements.FirstOrDefault(n => n.Tag == "body");

    public UiChange Apply(JsonElement patch, bool replace)
    {
        if (replace)
        {
            nodes.Clear();
            parents.Clear();
            ids.Clear();
        }
        Rev = patch.TryGetProperty("rev", out var rev) ? rev.GetInt64() : Rev;
        if (patch.TryGetProperty("root", out var root))
        {
            RootNid = root.GetInt64();
        }
        var removed = new List<long>();
        if (patch.TryGetProperty("removed", out var rm) && rm.ValueKind == JsonValueKind.Array)
        {
            foreach (var r in rm.EnumerateArray())
            {
                var nid = r.GetInt64();
                if (nodes.Remove(nid, out var old) && old.Id is { } oldId && ids.TryGetValue(oldId, out var cur) && cur == nid)
                {
                    ids.Remove(oldId);
                }
                parents.Remove(nid);
                removed.Add(nid);
            }
        }
        var changed = new List<UiNode>();
        if (patch.TryGetProperty("nodes", out var ns) && ns.ValueKind == JsonValueKind.Array)
        {
            foreach (var j in ns.EnumerateArray())
            {
                var n = UiNode.Parse(j);
                n.Doc = this;
                if (nodes.TryGetValue(n.Nid, out var old) && old.Id is { } oldId && oldId != n.Id && ids.TryGetValue(oldId, out var cur) && cur == n.Nid)
                {
                    ids.Remove(oldId);
                }
                nodes[n.Nid] = n;
                if (!string.IsNullOrEmpty(n.Id))
                {
                    ids[n.Id] = n.Nid;
                }
                foreach (var c in n.ChildNids)
                {
                    parents[c] = n.Nid;
                }
                changed.Add(n);
            }
        }
        var requests = new List<UiRequest>();
        if (patch.TryGetProperty("requests", out var rq) && rq.ValueKind == JsonValueKind.Array)
        {
            foreach (var r in rq.EnumerateArray())
            {
                requests.Add(new UiRequest(
                    r.GetProperty("kind").GetString() ?? "",
                    r.TryGetProperty("nid", out var nid) ? nid.GetInt64() : 0,
                    r.TryGetProperty("key", out var key) ? key.GetString() : null,
                    r.TryGetProperty("data", out var data) ? data.Clone() : default));
            }
        }
        return new UiChange(changed, removed, requests);
    }
}
