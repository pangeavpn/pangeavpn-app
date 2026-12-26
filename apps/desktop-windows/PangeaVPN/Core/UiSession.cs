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
    // While Start waits for the first tree to settle, patches are applied
    // on the event thread as they come, under this gate.
    private readonly object gate = new();
    private readonly AutoResetEvent patched = new(false);
    private bool direct;
    private int stopped;
    // The last ui.event sent: the next one goes once it has been delivered.
    private readonly object sendGate = new();
    private Task sent = Task.CompletedTask;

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
    /// <param name="until">
    /// When set, Start returns once the tree satisfies it (or after
    /// timeoutMs): what the shell must know before it builds its window, such
    /// as the locale index.ts activates once the bridge answers. Patches that
    /// land meanwhile are applied without raising <see cref="Changed"/>.
    /// </param>
    /// <param name="meanwhile">
    /// Run on this thread each time <paramref name="wake"/> is set while
    /// Start waits: work the tree itself is waiting on (the host's answers
    /// to main.ts), which this thread would otherwise hold up by waiting.
    /// </param>
    public void Start(string? preview, Func<UiDocument, bool>? until = null, int timeoutMs = 2000, string? osLocale = null,
        WaitHandle? wake = null, Action? meanwhile = null)
    {
        lock (gate)
        {
            direct = until is not null;
            var snap = core.Call("ui.start", new
            {
                platform = "win32",
                preview,
                osLocale = osLocale ?? System.Globalization.CultureInfo.CurrentUICulture.Name,
            });
            Changed?.Invoke(Document.Apply(snap, replace: true));
        }
        if (until is null)
        {
            return;
        }
        var deadline = Environment.TickCount64 + timeoutMs;
        WaitHandle[] either = wake is null ? [patched] : [patched, wake];
        while (true)
        {
            meanwhile?.Invoke();
            lock (gate)
            {
                var left = deadline - Environment.TickCount64;
                var settled = until(Document);
                if (settled || left <= 0)
                {
                    direct = false;
                    if (!settled)
                    {
                        // What a start whose parts wait on each other looks
                        // like; windows-upgrade-test.ps1 fails on this line.
                        UiLog.Write($"ui: no first tree within {timeoutMs} ms; the window is built without it");
                    }
                    return;
                }
            }
            WaitHandle.WaitAny(either, (int)Math.Max(1, deadline - Environment.TickCount64));
        }
    }

    private void OnCoreEvent(CoreEvent e)
    {
        if (e.Type != "ui.patch")
        {
            return;
        }
        lock (gate)
        {
            if (direct)
            {
                Document.Apply(e.Data, replace: false);
                patched.Set();
                return;
            }
        }
        ui.TryEnqueue(() => Changed?.Invoke(Document.Apply(e.Data, replace: false)));
    }

    private void Send(object ev)
    {
        // Input is applied on the presenter's loop and answered by a patch,
        // so nothing waits for it here.
        // After Dispose there is no presenter to take it: a view that is
        // closing still reports a blur or a resize on its way out.
        if (Volatile.Read(ref stopped) != 0)
        {
            return;
        }
        // One after another, in the order they were made, as a page gets
        // its events: each its own task, they raced, and a keystroke's
        // input could land after the next one's (the field kept the older
        // value) or a row's visibility before the room its path has.
        lock (sendGate)
        {
            sent = sent.ContinueWith(_ =>
            {
                try
                {
                    core.Call("ui.event", ev);
                }
                catch (Exception e)
                {
                    // One sent just before Dispose finds no presenter either.
                    if (Volatile.Read(ref stopped) == 0)
                    {
                        UiLog.Write($"ui.event failed: {e.Message}");
                    }
                }
            }, CancellationToken.None, TaskContinuationOptions.None, TaskScheduler.Default);
        }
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
        Volatile.Write(ref stopped, 1);
        core.EventReceived -= OnCoreEvent;
        try
        {
            core.Call("ui.stop");
        }
        catch (CoreException)
        {
            // The core has stopped already.
        }
    }
}
