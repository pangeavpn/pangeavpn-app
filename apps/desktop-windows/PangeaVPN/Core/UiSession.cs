using System.Text.Json;
using Microsoft.UI.Dispatching;

namespace PangeaVPN.Core;

/// <summary>
/// What index.ts read back from layout for one element, in CSS pixels
/// (ui.Geometry): its bounding rect and scroll metrics.
/// </summary>
public sealed record UiGeometry(
    [property: System.Text.Json.Serialization.JsonPropertyName("top")] double Top,
    [property: System.Text.Json.Serialization.JsonPropertyName("bottom")] double Bottom,
    [property: System.Text.Json.Serialization.JsonPropertyName("left")] double Left,
    [property: System.Text.Json.Serialization.JsonPropertyName("right")] double Right,
    [property: System.Text.Json.Serialization.JsonPropertyName("scrollTop")] double ScrollTop = 0,
    [property: System.Text.Json.Serialization.JsonPropertyName("scrollHeight")] double ScrollHeight = 0,
    [property: System.Text.Json.Serialization.JsonPropertyName("clientHeight")] double ClientHeight = 0,
    [property: System.Text.Json.Serialization.JsonPropertyName("clientWidth")] double ClientWidth = 0,
    [property: System.Text.Json.Serialization.JsonPropertyName("scrollWidth")] double ScrollWidth = 0,
    [property: System.Text.Json.Serialization.JsonPropertyName("offsetTop")] double OffsetTop = 0,
    [property: System.Text.Json.Serialization.JsonPropertyName("offsetHeight")] double OffsetHeight = 0);

/// <summary>
/// The shell's end of the presenter (desktopcore/ui): starts it, keeps
/// <see cref="Document"/> in step with its patches on the UI thread, and
/// sends input back as ui.event. Views read the tree by element id and
/// redraw in <see cref="Changed"/>; they hold no logic of their own.
/// </summary>
public sealed class UiSession : IDisposable
{
    private readonly CoreClient core;
    private readonly DispatcherQueue ui;

    public UiDocument Document { get; } = new();

    /// <summary>Raised on the UI thread after each snapshot or patch is applied.</summary>
    public event Action<UiChange>? Changed;

    public UiSession(CoreClient core, DispatcherQueue ui)
    {
        this.core = core;
        this.ui = ui;
        core.EventReceived += OnCoreEvent;
    }

    /// <summary>
    /// ui.start. preview is a preview-server query ("state=CONNECTED"): the
    /// presenter then runs against the Go mock bridge instead of the daemon.
    /// </summary>
    public void Start(string? preview, string? osLocale = null)
    {
        var snap = core.Call("ui.start", new
        {
            platform = "win32",
            preview,
            osLocale = osLocale ?? System.Globalization.CultureInfo.CurrentUICulture.Name,
        });
        Changed?.Invoke(Document.Apply(snap, replace: true));
    }

    private void OnCoreEvent(CoreEvent e)
    {
        if (e.Type != "ui.patch")
        {
            return;
        }
        ui.TryEnqueue(() => Changed?.Invoke(Document.Apply(e.Data, replace: false)));
    }

    private void Send(object ev)
    {
        // Input is applied on the presenter's loop and answered by a patch,
        // so nothing waits for it here.
        _ = core.CallAsync("ui.event", ev).ContinueWith(
            t => System.Diagnostics.Debug.WriteLine($"ui.event failed: {t.Exception?.GetBaseException().Message}"),
            TaskContinuationOptions.OnlyOnFaulted);
    }

    private long Nid(string id) => Document[id]?.Nid ?? 0;

    public void Click(UiNode node) => Send(new { type = "click", nid = node.Nid });

    public void Click(string id)
    {
        if (Document[id] is { } n)
        {
            Click(n);
        }
    }

    public void Input(UiNode node, string value, int? selectionStart = null) =>
        Send(new { type = "input", nid = node.Nid, value, selectionStart });

    public void Input(string id, string value, int? selectionStart = null)
    {
        if (Document[id] is { } n)
        {
            Input(n, value, selectionStart);
        }
    }

    public void Change(UiNode node, string value) => Send(new { type = "change", nid = node.Nid, value });

    /// <summary>A key the user pressed, by its DOM name ("Enter", "Escape", "ArrowDown"…). Null node = the focused element.</summary>
    public void KeyDown(UiNode? node, string key) => Send(new { type = "keydown", nid = node?.Nid ?? 0, key });

    public void Focus(UiNode? node) => Send(new { type = "focus", nid = node?.Nid ?? 0 });

    public void PointerDown(UiNode node, double x, double y) => Send(new { type = "pointerdown", nid = node.Nid, clientX = x, clientY = y });

    public void PointerEnter(UiNode node) => Send(new { type = "pointerenter", nid = node.Nid });

    public void PointerMove(double x, double y) => Send(new { type = "pointermove", clientX = x, clientY = y });

    public void Scroll(UiNode node, UiGeometry geometry) => Send(new { type = "scroll", nid = node.Nid, geometry });

    public void Geometry(IReadOnlyDictionary<long, UiGeometry> layout) =>
        Send(new { type = "geometry", layout = layout.ToDictionary(kv => kv.Key.ToString(), kv => kv.Value) });

    public void Visible(IEnumerable<long> nids) => Send(new { type = "visible", nids = nids.ToArray() });

    public void Visibility(bool hidden) => Send(new { type = "visibility", hidden });

    public void WindowFocus() => Send(new { type = "windowFocus" });

    public void Dispose()
    {
        core.EventReceived -= OnCoreEvent;
        try
        {
            core.Call("ui.stop");
        }
        catch (CoreException)
        {
        }
    }
}
