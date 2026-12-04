using System.Text.Json;

namespace PangeaVPN.Core;

/// <summary>A failed core call. <see cref="Code"/> is what the UI localises from.</summary>
public sealed class CoreException(string code, string message) : Exception(message)
{
    public string Code { get; } = code;
}

/// <summary>One event from the core: "status" (daemon StatusResponse) or "daemon" (reachability).</summary>
public sealed record CoreEvent(string Type, JsonElement Data);

/// <summary>
/// Managed face of desktopcore. Calls block in Go, so they run on the thread
/// pool; events are drained on one background thread and raised there, so
/// subscribers must marshal to the UI thread themselves.
/// </summary>
public sealed class CoreClient : IDisposable
{
    private readonly CancellationTokenSource stop = new();
    private Thread? eventThread;

    public event Action<CoreEvent>? EventReceived;

    public CoreClient(string version)
    {
        NativeMethods.PangeaCoreInit(version);
    }

    public Task<JsonElement> CallAsync(string method, object? args = null) =>
        Task.Run(() => Call(method, args));

    /// <summary>
    /// Calls the core on this thread. Only for methods that answer from memory
    /// (view.*, i18n.*): anything that touches the network belongs in CallAsync.
    /// </summary>
    public JsonElement Call(string method, object? args = null)
    {
        var json = args is null ? null : JsonSerializer.Serialize(args);
        var raw = NativeMethods.TakeString(NativeMethods.PangeaCoreCall(method, json))
            ?? throw new CoreException("internal", "core returned no reply");
        using var doc = JsonDocument.Parse(raw);
        var root = doc.RootElement;
        if (root.GetProperty("ok").GetBoolean())
        {
            return root.TryGetProperty("result", out var result) ? result.Clone() : default;
        }
        var error = root.GetProperty("error");
        throw new CoreException(
            error.GetProperty("code").GetString() ?? "internal",
            error.GetProperty("message").GetString() ?? "");
    }

    public void StartEvents()
    {
        if (eventThread is not null)
        {
            return;
        }
        eventThread = new Thread(EventLoop) { IsBackground = true, Name = "pangeacore-events" };
        eventThread.Start();
    }

    private void EventLoop()
    {
        while (!stop.IsCancellationRequested)
        {
            var raw = NativeMethods.TakeString(NativeMethods.PangeaCoreNextEvent(500));
            if (raw is null)
            {
                continue;
            }
            using var doc = JsonDocument.Parse(raw);
            var root = doc.RootElement;
            var type = root.GetProperty("type").GetString() ?? "";
            var data = root.TryGetProperty("data", out var d) ? d.Clone() : default;
            EventReceived?.Invoke(new CoreEvent(type, data));
        }
    }

    public void Dispose()
    {
        stop.Cancel();
        eventThread?.Join(TimeSpan.FromSeconds(1));
        NativeMethods.PangeaCoreShutdown();
        stop.Dispose();
    }
}
