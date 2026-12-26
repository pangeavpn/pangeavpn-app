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
internal sealed partial class PresenterShell : IDisposable
{
    private MainWindow window = null!;
    private readonly UiSession session;
    // The page's live regions: what they gain is spoken (AriaView.Announce).
    private readonly AriaLive live = new();
    private readonly Queue<string> clicks = new();
    private readonly HashSet<FrameworkElement> wired = [];
    // Every named element under the window, user controls' own included, by element id.
    private readonly Dictionary<string, FrameworkElement> named = [];
    private readonly UiActions ui;
    private readonly Dictionary<string, TextBox> fields = [];
    // Held: a collected DispatcherQueueTimer never fires.
    private Microsoft.UI.Dispatching.DispatcherQueueTimer? clickTimer;
    private bool syncing;
    private bool? settingsShown;
    private bool? menuShown;
    private string? accountShown;
    private Views.SettingsView? settings;
    private Views.HeaderMenu? menu;

    public UiDocument Document => session.Document;

    /// <summary>
    /// Starts the presenter. Its first tree already says the language, the
    /// theme and the accent, which the window is built in; <see cref="Attach"/>
    /// then binds the window.
    /// </summary>
    /// <param name="host">
    /// The host main.ts drives, when there is one: its calls are answered
    /// while this waits for the first tree, which waits on them.
    /// </param>
    public PresenterShell(CoreClient core, Microsoft.UI.Dispatching.DispatcherQueue ui, string? preview, HostService? host = null)
    {
        session = new UiSession(core, ui);
        this.ui = new UiActions(session);
        session.Changed += OnChanged;
        core.StartEvents();
        // click=<id>,<id>…: clicked in turn after load, as the parity
        // oracle's --eval clicks the renderer (shell-side; not sent on).
        if (preview is not null)
        {
            var parts = preview.Split('&').ToList();
            var click = parts.FirstOrDefault(p => p.StartsWith("click=", StringComparison.Ordinal));
            if (click is not null)
            {
                parts.Remove(click);
                foreach (var id in Uri.UnescapeDataString(click["click=".Length..]).Split(',', StringSplitOptions.RemoveEmptyEntries))
                {
                    clicks.Enqueue(id);
                }
                preview = string.Join('&', parts);
            }
        }
        // initLocale runs once getLocale answers; index.html has lang="en"
        // already, so its dir is the sign.
        session.Start(preview, d => d.Root?.Attr("dir") is { Length: > 0 },
            wake: host?.CallWaiting, meanwhile: host is null ? null : host.RunWaitingCalls);
    }

    /// <summary>html[lang]: the locale index.ts activated.</summary>
    public string? Lang => session.Document.Root?.Attr("lang");

    /// <summary>html[data-theme="light"].</summary>
    public bool Light => session.Document.Root?.Attr("data-theme") == "light";

    /// <summary>The accent theme --accent-rgb names.</summary>
    public string? Accent => AccentOf(session.Document.Root?.Css("--accent-rgb"));

    /// <summary>Binds the window: from here every patch redraws it.</summary>
    public void Attach(MainWindow window)
    {
        this.window = window;
        if (window.Content is FrameworkElement root)
        {
            settings = root.FindName("SettingsView") as Views.SettingsView;
            menu = root.FindName("HeaderMenu") as Views.HeaderMenu;
            if (settings is not null)
            {
                settings.Changed += OnSettingChanged;
                WireSplit(settings);
            }
            if (menu is not null)
            {
                // index.ts closes the menu on a document click outside it.
                menu.OutsidePressed += () =>
                {
                    if (session.Document.Body is { } body)
                    {
                        session.Click(body);
                    }
                };
            }
            BindOverlays(root);
            root.Loaded += (_, _) =>
            {
                Wire(root);
                Describe(session.Document);
            };
            root.AddHandler(UIElement.KeyDownEvent, new KeyEventHandler(OnKeyDown), handledEventsToo: false);
        }
        window.Activated += (_, e) =>
        {
            if (e.WindowActivationState != WindowActivationState.Deactivated)
            {
                session.WindowFocus();
            }
        };
        window.VisibilityChanged += (_, e) =>
        {
            Motion.SetWindowMinimized(!e.Visible);
            session.Visibility(!e.Visible);
            Catch();
        };
        window.AppWindow.Changed += (sender, e) =>
        {
            if (e.DidVisibilityChange)
            {
                Motion.SetWindowHidden(!sender.IsVisible);
                Catch();
            }
        };
        OnChanged(new UiChange([], [], []));
        if (clicks.Count > 0)
        {
            clickTimer = window.DispatcherQueue.CreateTimer();
            clickTimer.Interval = TimeSpan.FromMilliseconds(700);
            clickTimer.Tick += (t, _) =>
            {
                if (clicks.TryDequeue(out var id))
                {
                    // id=value types the value into the field, as the oracle's --eval sets it.
                    if (id.Split('=', 2) is [var field, var value] && session.Document[field] is { } input)
                    {
                        UiLog.Write($"ui: preview input {field}");
                        session.Input(input, value, value.Length);
                        return;
                    }
                    // scroll:<Name> scrolls that scroll viewer to its end, as the oracle sets scrollTop.
                    if (id.StartsWith("scroll:", StringComparison.Ordinal))
                    {
                        // The settings view keeps its own names (SettingsPane, SettingsNav).
                        var name = id["scroll:".Length..];
                        if (((window?.Content as FrameworkElement)?.FindName(name) ?? settings?.Element(name)) is ScrollViewer scroller)
                        {
                            scroller.ChangeView(null, scroller.ScrollableHeight, null, disableAnimation: true);
                        }
                        return;
                    }
                    // An id, .class for the first element with that class, or "id .class" for the first under that id.
                    var node = id.Split(' ', 2) is [var scope, var cls]
                        ? session.Document[scope]?.FindClass(cls.TrimStart('.'))
                        : id.StartsWith('.') ? session.Document.Root?.FindClass(id[1..]) : session.Document[id];
                    UiLog.Write($"ui: preview click {id} (nid {node?.Nid})");
                    if (node is not null)
                    {
                        session.Click(node);
                    }
                }
                else
                {
                    t.Stop();
                }
            };
            clickTimer.Start();
        }
    }

    private static string IdOf(string name) => char.ToLowerInvariant(name[0]) + name[1..];

    private static string NameOf(string id) => char.ToUpperInvariant(id[0]) + id[1..];

    // The page changed while the window was out of sight, and was not drawn.
    private bool stale;

    // Back in sight: draw what was skipped.
    private void Catch()
    {
        if (stale && Motion.WindowShowing)
        {
            OnChanged(new UiChange([], [], []));
        }
    }

    private void OnChanged(UiChange change)
    {
        if (window is null)
        {
            return;
        }
        // Each change redraws the views from the whole page, and a connected
        // app's page changes every second (its timer). Hidden in the tray or
        // minimized, which is where the app spends its life, that was a
        // twentieth of a core spent drawing for nobody. The page is drawn
        // once when the window is next shown. A change that asks the shell
        // to do something is still drawn and carried out as it comes, and a
        // screen reader is still told what a live region says.
        var draw = Motion.WindowShowing || change.Requests.Count > 0;
        stale = !draw;
        syncing = true;
        try
        {
            if (draw)
            {
                Sync();
            }
            foreach (var a in live.Update(session.Document))
            {
                Controls.AriaView.Announce(window.Content, a);
            }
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
        SyncMenu(d);
        SyncSettings(d);
        SyncOverlays(d);
        if (window.Content is FrameworkElement content && content.FindName("Login") is FrameworkElement login)
        {
            // The sign-in screen's moving parts; the rest is static text.
            Mirror(login, d, "loginChooser", "browserSignInBtn", "cachedTokenBtn", "loginScreenBtn", "loginScreenMessage",
                "browserSignInPanel", "browserSignInStatus", "browserSignInPairCode", "browserSignInCodeForm",
                "browserSignInCodeBtn", "browserSignInEnterCodeBtn", "browserSignInCancelBtn");
            // .browser-signin-pair:empty is not drawn, nor its frame.
            if (login.FindName("BrowserSignInPairBox") is FrameworkElement pair)
            {
                pair.Visibility = d["browserSignInPairCode"] is { Hidden: false } code && code.TextContent.Length > 0
                    ? Visibility.Visible
                    : Visibility.Collapsed;
            }
        }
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
            Describe(d);
            // A layer or a settings pane shown for the first time has its
            // controls in the tree once it is laid out: wire and describe
            // them then, not a patch later.
            var showing = Views.SettingsFromDom.OpenSubpane(d) + string.Concat(
                (root as Panel)?.Children.Select(c => c.Visibility == Visibility.Visible ? '1' : '0') ?? []);
            if (showing != shown)
            {
                shown = showing;
                window.DispatcherQueue.TryEnqueue(Microsoft.UI.Dispatching.DispatcherQueuePriority.Low, () =>
                {
                    Wire(root);
                    Describe(session.Document);
                });
            }
        }
    }

    // ── For a screen reader ────────────────────────────────────

    // The layers and the settings pane showing at the last patch.
    private string? shown;

    // The elements index.html gives a class and no id, by the control that
    // draws each: its name, or the class it carries as its tag.
    private static readonly (string Name, string? Scope, string Class)[] Classed =
    [
        ("brandLogo", null, "brand-logo"),
        ("loginBrand", "loginScreen", "login-brand"),
        ("loginOrText", "loginChooser", "login-or"),
        ("logsToggle", "logsSection", "collapse-toggle"),
        ("daemon-recovery-brand", "daemonRecoveryScreen", "daemon-recovery-brand"),
        ("recoveryCode", "daemonRecoveryScreen", "daemon-recovery-code"),
    ];

    private static readonly HashSet<string> ClassedTags = [.. Classed.Select(c => c.Name)];

    // The window's layers (the children of its root), by the element each draws.
    private static readonly (string Id, string[] Layers)[] Layers =
    [
        ("loadingScreen", ["loadingView"]),
        ("daemonRecoveryScreen", ["daemonRecoveryView"]),
        ("toastContainer", ["toastContainer"]),
        ("loginScreen", ["login"]),
        ("deviceLimitScreen", ["deviceLimitView"]),
        ("devicesModal", ["devicesView"]),
        ("diagnosticsModal", ["diagnosticsView"]),
        ("updateOverlay", ["updateView"]),
        ("settingsOverlay", ["settingsView"]),
        ("serverPickerOverlay", ["serverPicker"]),
    ];

    // <main class="shell">: the header and its menu, the stage, the logs, and what lies over the stage.
    private static readonly string[] ShellLayers = ["shellScroll", "expiredView", "uiMessage", "headerMenu", "multihopPopover"];

    /// <summary>
    /// Tells UI Automation what the page told Chromium's accessibility
    /// tree. A control named after an element id is that element: its
    /// name, description, role and states are read off it (Aria), as are
    /// those of the few elements found by class and of the settings rows
    /// with no id. And a layer the page has hidden, made inert under an
    /// overlay or aria-hidden is left out while the shell still draws it.
    /// </summary>
    private void Describe(UiDocument d)
    {
        foreach (var (id, el) in named)
        {
            if (d[id] is { } node)
            {
                AriaView.Apply(el, node);
            }
        }
        foreach (var (name, scope, cls) in Classed)
        {
            if (named.TryGetValue(name, out var el))
            {
                AriaView.Apply(el, (scope is null ? d.Root : d[scope])?.FindClass(cls));
            }
        }
        settings?.Describe(d);

        void Away(UiNode? node, string[] layers)
        {
            foreach (var layer in layers)
            {
                if (named.TryGetValue(layer, out var el))
                {
                    AriaView.SetAway(el, Aria.Away(node));
                }
            }
        }
        Away(d.Body?.Elements.FirstOrDefault(n => n.Has("shell")), ShellLayers);
        foreach (var (id, layers) in Layers)
        {
            Away(d[id], layers);
        }
    }

    /// <summary>
    /// Plain one-to-one elements: [hidden] collapses, a button's label and
    /// disabled state and a text block's text are the element's.
    /// </summary>
    private static void Mirror(FrameworkElement scope, UiDocument d, params string[] ids)
    {
        foreach (var id in ids)
        {
            if (d[id] is not { } node || scope.FindName(NameOf(id)) is not FrameworkElement el)
            {
                continue;
            }
            el.Visibility = node.Hidden ? Visibility.Collapsed : Visibility.Visible;
            switch (el)
            {
                case ButtonBase button:
                    button.IsEnabled = !node.Disabled;
                    if (button.Content is null or string)
                    {
                        button.Content = node.TextContent.Trim();
                    }
                    break;
                case TextBlock text:
                    text.Text = node.TextContent;
                    break;
            }
        }
    }

    // #menuDropdown.open
    private void SyncMenu(UiDocument d)
    {
        if (menu is null || d["menuDropdown"] is not { } dropdown)
        {
            return;
        }
        menu.UpdateAvailable = d["menuUpdateBtn"] is { Hidden: false };
        var open = dropdown.Has("open");
        if (open == (menuShown ?? false))
        {
            return;
        }
        menuShown = open;
        if (open)
        {
            _ = menu.OpenAsync();
        }
        else
        {
            menu.Close();
        }
    }

    // #settingsOverlay.visible, the picker pane shown, and the revealed account number.
    private void SyncSettings(UiDocument d)
    {
        if (settings is null || d["settingsOverlay"] is not { } overlay)
        {
            return;
        }
        settings.Render(Views.SettingsFromDom.Build(d));
        settings.RenderSplitTree(d, ui);
        var open = overlay.Has("visible");
        if (open != (settingsShown ?? false))
        {
            settingsShown = open;
            if (open)
            {
                settings.Open();
            }
            else
            {
                settings.Close();
            }
        }
        if (open)
        {
            settings.ShowSubpane(Views.SettingsFromDom.OpenSubpane(d));
        }
        var revealed = d["accountNumberCopyBtn"] is { Hidden: false } ? d["accountNumberValue"]?.TextContent : null;
        if (revealed != accountShown)
        {
            accountShown = revealed;
            if (revealed is null)
            {
                settings.HideAccountNumber();
            }
            else
            {
                settings.RevealAccountNumber(revealed);
            }
        }
    }

    /// <summary>
    /// What split.go learns from layout in the renderer: the rows of the
    /// excluded-apps list that came into view (it fetches their icons and
    /// trims their paths to the room each has), the section coming into
    /// view and the pointer over the picker button (both start the app scan
    /// before the picker opens).
    /// </summary>
    private void WireSplit(Views.SettingsView view)
    {
        view.SplitRowsSeen += seen =>
        {
            var room = seen.Where(r => r.Path != 0 && r.ClientWidth > 0)
                .ToDictionary(r => r.Path, r => new UiGeometry(0, 0, 0, 0, ClientWidth: r.ClientWidth, ScrollWidth: r.ScrollWidth));
            if (room.Count > 0)
            {
                session.Geometry(room);
            }
            session.Visible(seen.Select(r => r.Row));
        };
        view.SplitSectionSeen += () =>
        {
            if (session.Document["secSplitTunnel"] is { } section)
            {
                session.Visible([section.Nid]);
            }
        };
        if (view.FindName("SplitTunnelPickerBtn") is UIElement picker)
        {
            picker.PointerEntered += (_, _) =>
            {
                if (session.Document["splitTunnelPickerBtn"] is { } node)
                {
                    session.PointerEnter(node);
                }
            };
        }
    }

    /// <summary>A settings control changed: the DOM event the same change makes in the renderer.</summary>
    private void OnSettingChanged(string name, object? value)
    {
        var d = session.Document;
        UiNode? Row(string hostId, string attr, string? v) =>
            d[hostId]?.FindAll(n => n.Attr(attr) == v).FirstOrDefault();
        switch (name)
        {
            case "AccentSwatches":
                if (d.Root?.FindAll(n => n.Attr("data-accent") == value as string).FirstOrDefault() is { } swatch)
                {
                    session.Click(swatch);
                }
                break;
            case "RegionStyleOptions":
                if (Row("regionStyleOptions", "data-style", value as string) is { } style)
                {
                    session.Click(style);
                }
                break;
            case "PreferredTransportSelect":
                if (Row("transportOptions", "data-value", value as string) is { } option)
                {
                    session.Click(option);
                }
                else if (d["preferredTransportSelect"] is { } select)
                {
                    session.Change(select, value as string ?? "");
                }
                break;
            case "SplitTunnelSearch":
                // Its keystrokes already go out as input events.
                break;
            default:
                if (d[IdOf(name)] is not { } node)
                {
                    break;
                }
                if (value is bool on)
                {
                    // A switch is a checkbox: clicking flips it and fires input and change.
                    if (node.Checked != on)
                    {
                        session.Click(node);
                    }
                }
                else
                {
                    // Selects, and fields committed on Enter or blur.
                    session.Change(node, value as string ?? "");
                }
                break;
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
                named.TryAdd(id, fe);
                switch (fe)
                {
                    // Settings switches report through SettingsView.Changed; wiring
                    // their clicks too would flip the checkbox twice.
                    case ButtonBase button when button is not SwitchBox:
                        button.Click += (_, _) => session.Click(id);
                        break;
                    // Text the renderer listens on (the version's five taps): a
                    // tap is a click. Not inside a button, whose own click covers it.
                    case TextBlock text when !InButton(text):
                        WireLinks(text);
                        // Every click is a click to the page. Left on, the
                        // second of two quick taps is a DoubleTapped and no
                        // Tapped: five quick clicks on the version were
                        // three, and verbose errors stayed off.
                        text.IsDoubleTapEnabled = false;
                        text.Tapped += (_, e) =>
                        {
                            if (session.Document[id] is { } node)
                            {
                                e.Handled = true;
                                session.Click(node);
                            }
                        };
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
            else if (child is FrameworkElement { Tag: string tag } drawn && string.IsNullOrEmpty(drawn.Name)
                && ClassedTags.Contains(tag))
            {
                // No name of its own: Describe finds it by the class it has for a tag.
                named.TryAdd(tag, drawn);
            }
            Wire(child);
        }
    }

    /// <summary>
    /// Something asked to open a link no element of the renderer's handles:
    /// main.ts decides ("window.open"), as setWindowOpenHandler did.
    /// </summary>
    public event Action<string>? LinkRequested;

    // A text's links (#loginDashboardLink): a click is a click on the <a>,
    // whose handler opens it; one with no element asks main.ts.
    private void WireLinks(TextBlock text)
    {
        foreach (var link in text.Inlines.OfType<Microsoft.UI.Xaml.Documents.Hyperlink>())
        {
            if (string.IsNullOrEmpty(link.Name))
            {
                continue;
            }
            var id = IdOf(link.Name);
            link.Click += (_, _) =>
            {
                if (session.Document[id] is { } node)
                {
                    session.Click(node);
                }
                else if (link.NavigateUri is { } uri)
                {
                    LinkRequested?.Invoke(uri.ToString());
                }
            };
        }
    }

    private static bool InButton(DependencyObject el)
    {
        for (var p = VisualTreeHelper.GetParent(el); p is not null; p = VisualTreeHelper.GetParent(p))
        {
            if (p is ButtonBase)
            {
                return true;
            }
        }
        return false;
    }

    // Region tiles are rebuilt by Render: tile i is the i-th .region-row.
    private void WireRegionTiles(FrameworkElement root)
    {
        if (root.FindName("RegionSlots") is not Panel slots || session.Document["regionSlots"] is not { } host)
        {
            return;
        }
        var rows = host.Elements.Where(n => n.Has("region-row")).ToList();
        var tiles = HeroRows.Of(slots);
        for (var i = 0; i < tiles.Count && i < rows.Count; i++)
        {
            // Its name and its states (aria-current, the entry slot's aria-expanded), which change with no new tile.
            AriaView.Apply(tiles[i], rows[i]);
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
        // The control named after the element's id, or the one a view built for it.
        var target = (node?.Id is { Length: > 0 } id && named.TryGetValue(id, out var el) ? el as Control : null)
            ?? ui.ControlOf(r.Nid);
        switch (r.Kind)
        {
            case "focus" when target is not null:
                if (target.IsLoaded)
                {
                    target.Focus(FocusState.Programmatic);
                }
                else
                {
                    // Built in this very patch: focus it once it is in the tree.
                    void Focus(object s, RoutedEventArgs e)
                    {
                        target.Loaded -= Focus;
                        target.Focus(FocusState.Programmatic);
                    }
                    target.Loaded += Focus;
                }
                break;
            case "scrollTop" when node?.Id is { Length: > 0 } sid && ScrollerOf(named.GetValueOrDefault(sid)) is { } scroller:
                if (r.Data.TryGetProperty("top", out var top))
                {
                    scroller.ChangeView(null, top.GetDouble(), null, disableAnimation: true);
                }
                break;
            case "select" when target is TextBox field:
                if (field.IsLoaded)
                {
                    field.SelectAll();
                }
                else
                {
                    void Select(object s, RoutedEventArgs e)
                    {
                        field.Loaded -= Select;
                        field.SelectAll();
                    }
                    field.Loaded += Select;
                }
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
                    var value = text.GetString() ?? "";
                    package.SetText(value);
                    if (r.Data.TryGetProperty("secret", out var secret) && secret.GetBoolean())
                    {
                        CopySecret(package, value);
                    }
                    else
                    {
                        Clipboard.SetContent(package);
                    }
                }
                break;
        }
    }

    // A credential stays out of clipboard history and the cloud clipboard, and
    // is cleared after two minutes unless something else has been copied.
    private static async void CopySecret(DataPackage package, string value)
    {
        Clipboard.SetContentWithOptions(package, new ClipboardContentOptions
        {
            IsAllowedInHistory = false,
            IsRoamable = false,
        });
        await System.Threading.Tasks.Task.Delay(TimeSpan.FromSeconds(120));
        try
        {
            var now = Clipboard.GetContent();
            if (now.Contains(StandardDataFormats.Text) && await now.GetTextAsync() == value)
            {
                Clipboard.Clear();
            }
        }
        catch (Exception)
        {
            // Another process holds the clipboard; the number stays.
        }
    }

    // The element's scroll box: the control itself, or for a pane whose head
    // stays put (#splitTunnelPane) the scroll viewer under that head.
    private static ScrollViewer? ScrollerOf(FrameworkElement? el)
    {
        if (el is null or ScrollViewer)
        {
            return el as ScrollViewer;
        }
        var queue = new Queue<DependencyObject>([el]);
        while (queue.TryDequeue(out var at))
        {
            for (var i = 0; i < VisualTreeHelper.GetChildrenCount(at); i++)
            {
                var child = VisualTreeHelper.GetChild(at, i);
                if (child is ScrollViewer found)
                {
                    return found;
                }
                // A text box's own scroll viewer is not the pane's.
                if (child is not TextBox)
                {
                    queue.Enqueue(child);
                }
            }
        }
        return null;
    }

    public void Dispose() => session.Dispose();
}
