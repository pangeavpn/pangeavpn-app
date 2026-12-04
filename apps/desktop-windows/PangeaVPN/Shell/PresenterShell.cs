using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Controls.Primitives;
using Microsoft.UI.Xaml.Input;
using Microsoft.UI.Xaml.Media;
using PangeaVPN.Controls;
using PangeaVPN.Core;
using PangeaVPN.Theme;
using Windows.ApplicationModel.DataTransfer;
using Windows.System;

namespace PangeaVPN.Shell;

/// <summary>
/// Runs the window on the presenter (desktopcore/ui): every patch redraws
/// the views from the element tree, and input on a named control goes back
/// as the matching DOM event. A control named after an element id
/// (ServerConnectBtn for #serverConnectBtn) is wired by that name alone.
/// </summary>
internal sealed class PresenterShell : IDisposable
{
    private readonly MainWindow window;
    private readonly UiSession session;
    private readonly HashSet<FrameworkElement> wired = [];
    private readonly Dictionary<string, TextBox> fields = [];
    private bool syncing;

    public UiDocument Document => session.Document;

    public PresenterShell(CoreClient core, MainWindow window, string? preview)
    {
        this.window = window;
        session = new UiSession(core, window.DispatcherQueue);
        session.Changed += OnChanged;
        core.StartEvents();

        if (window.Content is FrameworkElement root)
        {
            root.Loaded += (_, _) => Wire(root);
            root.AddHandler(UIElement.KeyDownEvent, new KeyEventHandler(OnKeyDown), handledEventsToo: false);
        }
        window.Activated += (_, e) =>
        {
            if (e.WindowActivationState != WindowActivationState.Deactivated)
            {
                session.WindowFocus();
            }
        };
        window.VisibilityChanged += (_, e) => session.Visibility(!e.Visible);
        session.Start(preview);
    }

    private static string IdOf(string name) => char.ToLowerInvariant(name[0]) + name[1..];

    private static string NameOf(string id) => char.ToUpperInvariant(id[0]) + id[1..];

    private void OnChanged(UiChange change)
    {
        syncing = true;
        try
        {
            Sync();
            foreach (var r in change.Requests)
            {
                Carry(r);
            }
        }
        finally
        {
            syncing = false;
        }
    }

    private void Sync()
    {
        var d = session.Document;
        var html = d.Root;
        if (html is not null)
        {
            var light = html.Attr("data-theme") == "light";
            if (light != ThemeManager.IsLight)
            {
                ThemeManager.SetTheme(light);
            }
            if (AccentOf(html.Css("--accent-rgb")) is { } accent && accent != ThemeManager.Accent)
            {
                ThemeManager.SetAccent(accent);
            }
        }
        window.Render(Views.MainFromDom.Build(d));
        foreach (var (id, box) in fields)
        {
            if (d[id]?.Value is { } value && box.Text != value)
            {
                box.Text = value;
            }
        }
        if (window.Content is FrameworkElement root)
        {
            Wire(root);
            WireRegionTiles(root);
        }
    }

    // applyAccent writes --accent-rgb as "r g b"; the name is the theme with that colour.
    private static string? AccentOf(string? rgb)
    {
        var parts = rgb?.Split(' ', StringSplitOptions.RemoveEmptyEntries);
        if (parts is not { Length: 3 })
        {
            return null;
        }
        foreach (var (name, (color, _)) in ThemeManager.AccentThemes)
        {
            if ($"{color.R}" == parts[0] && $"{color.G}" == parts[1] && $"{color.B}" == parts[2])
            {
                return name;
            }
        }
        return null;
    }

    /// <summary>Hooks every named control under root to its element, once.</summary>
    private void Wire(DependencyObject root)
    {
        var count = VisualTreeHelper.GetChildrenCount(root);
        for (var i = 0; i < count; i++)
        {
            var child = VisualTreeHelper.GetChild(root, i);
            if (child is FrameworkElement fe && !string.IsNullOrEmpty(fe.Name) && wired.Add(fe))
            {
                var id = IdOf(fe.Name);
                switch (fe)
                {
                    case ButtonBase button:
                        button.Click += (_, _) => session.Click(id);
                        break;
                    case TextBox box:
                        fields[id] = box;
                        box.TextChanged += (_, _) =>
                        {
                            if (!syncing && session.Document[id] is { } node && node.Value != box.Text)
                            {
                                session.Input(node, box.Text, box.SelectionStart);
                            }
                        };
                        box.GotFocus += (_, _) => session.Focus(session.Document[id]);
                        break;
                }
            }
            Wire(child);
        }
    }

    // Region tiles are rebuilt by Render: tile i is the i-th .region-row.
    private void WireRegionTiles(FrameworkElement root)
    {
        if (root.FindName("RegionSlots") is not Panel slots || session.Document["regionSlots"] is not { } host)
        {
            return;
        }
        var rows = host.Elements.Where(n => n.Has("region-row")).ToList();
        var tiles = slots.Children.OfType<RegionTile>().ToList();
        for (var i = 0; i < tiles.Count && i < rows.Count; i++)
        {
            if (wired.Add(tiles[i]))
            {
                var key = rows[i].Key;
                tiles[i].Click += (_, _) =>
                {
                    var row = session.Document[host.Id!]?.Elements.FirstOrDefault(n => n.Key == key);
                    if (row is not null)
                    {
                        session.Click(row);
                    }
                };
            }
        }
    }

    private void OnKeyDown(object sender, KeyRoutedEventArgs e)
    {
        if (DomKey(e.Key) is { } key)
        {
            session.KeyDown(null, key);
        }
    }

    // KeyboardEvent.key for the keys index.ts listens for.
    private static string? DomKey(VirtualKey k) => k switch
    {
        VirtualKey.Escape => "Escape",
        VirtualKey.Enter => "Enter",
        VirtualKey.Tab => "Tab",
        VirtualKey.Space => " ",
        VirtualKey.Up => "ArrowUp",
        VirtualKey.Down => "ArrowDown",
        VirtualKey.Left => "ArrowLeft",
        VirtualKey.Right => "ArrowRight",
        VirtualKey.Home => "Home",
        VirtualKey.End => "End",
        VirtualKey.PageUp => "PageUp",
        VirtualKey.PageDown => "PageDown",
        VirtualKey.Back => "Backspace",
        VirtualKey.Delete => "Delete",
        _ => null,
    };

    /// <summary>Carries out what index.ts did through a browser API.</summary>
    private void Carry(UiRequest r)
    {
        var node = session.Document.ByNid(r.Nid);
        var target = node?.Id is { Length: > 0 } id && window.Content is FrameworkElement root
            ? root.FindName(NameOf(id)) as Control
            : null;
        switch (r.Kind)
        {
            case "focus":
                target?.Focus(FocusState.Programmatic);
                break;
            case "select":
                (target as TextBox)?.SelectAll();
                break;
            case "setSelectionRange" when target is TextBox box:
                if (r.Data.TryGetProperty("start", out var s) && r.Data.TryGetProperty("end", out var en))
                {
                    var start = Math.Min(s.GetInt32(), box.Text.Length);
                    box.Select(start, Math.Max(0, Math.Min(en.GetInt32(), box.Text.Length) - start));
                }
                break;
            case "clipboard":
                if (r.Data.TryGetProperty("text", out var text))
                {
                    var package = new DataPackage();
                    package.SetText(text.GetString() ?? "");
                    Clipboard.SetContent(package);
                }
                break;
        }
    }

    public void Dispose() => session.Dispose();
}
