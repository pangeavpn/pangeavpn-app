using System.Globalization;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Controls.Primitives;
using Microsoft.UI.Xaml.Input;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Animation;
using Microsoft.UI.Xaml.Shapes;
using PangeaVPN.Controls;
using PangeaVPN.Core;
using PangeaVPN.Theme;

namespace PangeaVPN.Views;

/// <summary>
/// Everything the settings overlay shows. Each field is read from one element
/// of the presenter's tree and is named after its id (settingsAccountBar →
/// SettingsAccountBar): a bool is "shown" for a section or row and "checked"
/// for a switch, a string is a text or a control's value. The texts the
/// renderer derives (the rail's values, the pickers' summaries, the
/// provisioning line) are taken as sent; left null, the view derives them
/// itself as updateSettingsSummaries does, which a preview relies on.
/// </summary>
public sealed record SettingsViewState
{
    /// <summary>Shown when signed in; #settingsAccountActions goes with it.</summary>
    public bool SettingsAccountBar { get; init; } = true;
    /// <summary>signInMethod "browser": no account number on this computer.</summary>
    public bool AccountBrowserNotice { get; init; }
    public bool MenuDevicesBtn { get; init; } = true;
    public string AccountSubscription { get; init; } = "—";
    /// <summary>#accountSubscription's warning colour (expired or none).</summary>
    public bool AccountSubscriptionWarn { get; init; }

    /// <summary>The checked row of #transportOptions (#preferredTransportSelect's value).</summary>
    public string TransportOptions { get; init; } = "auto";
    public bool TransportRaceToggle { get; init; } = true;
    public bool GamingModeToggle { get; init; }

    /// <summary>#hubMethodList's switches by method (hubDirectIpToggle → directIp).</summary>
    public IReadOnlyDictionary<string, bool> HubMethodList { get; init; } = new Dictionary<string, bool>();
    /// <summary>The method whose "In use" badge shows (hubDirectIpBadge → directIp), if any; it also lights #hubActiveDot.</summary>
    public string? HubBadge { get; init; }
    public string? HubActiveText { get; init; }
    public bool DeadDropToggle { get; init; }

    public bool AllowLanToggle { get; init; }
    public bool PostQuantumToggle { get; init; }
    public string DnsPresetSelect { get; init; } = "automatic";
    public string CustomDnsInput { get; init; } = "";
    public string WireguardMtuInput { get; init; } = "1380";

    /// <summary>The line #splitTunnelState shows: loading, unreachable or unsupported; "loaded" when hidden.</summary>
    public string SplitTunnelState { get; init; } = "loading";
    public bool SplitTunnelToggle { get; init; }
    /// <summary>The apps checked in #splitTunnelList.</summary>
    public int SplitTunnelList { get; init; }
    public string SplitTunnelCidrsInput { get; init; } = "";

    public bool LaunchAtStartupToggle { get; init; }
    public bool AutoConnectToggle { get; init; }
    public bool LockdownToggle { get; init; }
    public bool NotificationsToggle { get; init; }
    public bool PanicWipeToggle { get; init; }
    public bool HubInTunnelToggle { get; init; }
    /// <summary>"system" or a locale code.</summary>
    public string LanguageSelect { get; init; } = "system";
    /// <summary>The checked option of #regionStyleOptions.</summary>
    public string RegionStyleOptions { get; init; } = "tiles";
    /// <summary>Verbose errors on: the Developer section and its rail row show.</summary>
    public bool SecDeveloper { get; init; }
    public bool ShowInDockToggle { get; init; }
    public string SettingsVersion { get; init; } = "—";

    public string? SetTransportValue { get; init; }
    public string? SetProvisioningValue { get; init; }
    public string? SetNetworkValue { get; init; }
    public string? SetSplitTunnelValue { get; init; }
    public string? SetStartupValue { get; init; }
    public string? SetNotificationsValue { get; init; }
    public string? SetPanicValue { get; init; }
    public string? SetLanguageValue { get; init; }
    public string? SetAppearanceValue { get; init; }
    public string? SetDeveloperValue { get; init; }
    public string? TransportPickerValue { get; init; }
    public string? ProvisioningPickerValue { get; init; }
    public string? SplitTunnelPickerValue { get; init; }
}

/// <summary>
/// The full-screen settings (#settingsOverlay): the rail's nav scrolls the
/// pane to a section and a scroll spy lights the section at the top; the
/// pickers for censorship bypass, provisioning and excluded apps take over
/// the pane. Controls raise <see cref="Changed"/> and <see cref="Clicked"/>
/// with their element id, for the presenter to act on.
/// </summary>
public sealed partial class SettingsView : UserControl
{
    // index.html's <select id="preferredTransportSelect"> order (AutoCascadeOrder, direct WireGuard last).
    private static readonly string[] Transports =
        ["auto", "reality", "cloak", "shadowsocks", "hysteria2", "tuic", "naive", "anytls", "cdnws", "cdn", "tectonic", "wireguard"];

    private static readonly string[] HubMethodNames = ["directIp", "reality", "shadowsocks", "fronted", "normal"];

    // hubStatusText.ts HUB_METHOD_TITLE_KEYS, and the rows' hints.
    private static readonly Dictionary<string, (string Title, string Hint)> HubMethodKeys = new()
    {
        ["directIp"] = ("settings.provisioning.directIp.title", "settings.provisioning.directIp.hint"),
        ["reality"] = ("settings.provisioning.hubReality.title", "settings.provisioning.hubReality.hint"),
        ["shadowsocks"] = ("settings.provisioning.hubShadowsocks.title", "settings.provisioning.hubShadowsocks.hint"),
        ["fronted"] = ("settings.provisioning.hubFronted.title", "settings.provisioning.hubFronted.hint"),
        ["normal"] = ("settings.provisioning.hubNormal.title", "settings.provisioning.hubNormal.hint"),
    };

    private static readonly string[] DnsPresets = ["automatic", "adguard", "cloudflare", "quad9", "cloudflareFamily", "google", "custom"];

    private static readonly string[] AccentNames = ["terra", "purple", "ocean", "emerald", "rose"];

    private static readonly string[] RegionStyles = ["tiles", "classic", "ledger", "chips", "sheet", "poster", "drawer"];

    // index.ts REGION_STYLE_GLYPHS: each layout's thumbnail on a 40x28 grid in currentColor.
    private static readonly Dictionary<string, string> RegionGlyphs = new()
    {
        ["tiles"] = "<rect x=\"2\" y=\"4\" width=\"17\" height=\"20\" rx=\"3\"/><rect x=\"21\" y=\"4\" width=\"17\" height=\"20\" rx=\"3\"/><rect x=\"5\" y=\"7\" width=\"6\" height=\"4\" rx=\"1\" fill=\"currentColor\"/><rect x=\"24\" y=\"7\" width=\"6\" height=\"4\" rx=\"1\" fill=\"currentColor\"/><path d=\"M5 19h9M24 19h9\"/>",
        ["classic"] = "<rect x=\"2\" y=\"3\" width=\"36\" height=\"9\" rx=\"3\"/><rect x=\"2\" y=\"16\" width=\"36\" height=\"9\" rx=\"3\"/><rect x=\"5\" y=\"6\" width=\"5\" height=\"3\" rx=\"0.8\" fill=\"currentColor\"/><rect x=\"5\" y=\"19\" width=\"5\" height=\"3\" rx=\"0.8\" fill=\"currentColor\"/><path d=\"M13 7.5h12M13 20.5h12\"/>",
        ["ledger"] = "<path d=\"M2 5h36M2 12h36M2 19h36M2 26h36\"/><rect x=\"3\" y=\"7.5\" width=\"3\" height=\"2\" fill=\"currentColor\"/><path d=\"M9 8.5h12M9 15.5h12M9 22.5h12M29 8.5h7M29 15.5h7M29 22.5h7\"/>",
        ["chips"] = "<rect x=\"2\" y=\"4\" width=\"20\" height=\"9\" rx=\"4.5\" fill=\"currentColor\" fill-opacity=\"0.35\"/><rect x=\"24\" y=\"4\" width=\"14\" height=\"9\" rx=\"4.5\"/><rect x=\"6\" y=\"16\" width=\"16\" height=\"9\" rx=\"4.5\"/><rect x=\"24\" y=\"16\" width=\"11\" height=\"9\" rx=\"4.5\"/>",
        ["sheet"] = "<path d=\"M2 26V10a4 4 0 0 1 4-4h28a4 4 0 0 1 4 4v16\"/><path d=\"M17 3h6\"/><circle cx=\"8\" cy=\"13\" r=\"2\" fill=\"currentColor\"/><circle cx=\"8\" cy=\"21\" r=\"2\" fill=\"currentColor\"/><path d=\"M12 13h14M12 21h14M12 17h24\"/>",
        ["poster"] = "<rect x=\"2\" y=\"3\" width=\"36\" height=\"10\" rx=\"3\" fill=\"currentColor\" fill-opacity=\"0.3\"/><rect x=\"2\" y=\"15\" width=\"36\" height=\"10\" rx=\"3\" fill=\"currentColor\" fill-opacity=\"0.15\"/><path d=\"M6 8h12M6 20h10M31 7v2M33 7v2M31 19v2M33 19v2\"/>",
        ["drawer"] = "<rect x=\"2\" y=\"3\" width=\"36\" height=\"22\" rx=\"3\"/><path d=\"M22 3v22\"/><circle cx=\"9\" cy=\"12\" r=\"3.5\"/><path d=\"M26 8h9M26 13h9M26 18h9\"/>",
    };

    private const string Mask = "••••-••••-••••-••••-••••-••••";

    // Distance below the pane's top at which a section counts as current (SETTINGS_JUMP_GUTTER).
    private const double JumpGutter = 14;

    private readonly List<NavItem> navItems;
    private readonly Dictionary<string, ToggleRow> rows = [];
    private readonly Dictionary<string, SwitchBox> hubToggles = [];
    private readonly Dictionary<string, Border> hubBadges = [];
    private readonly Dictionary<string, TextBlock> hubResults = [];
    private readonly Dictionary<string, Button> hubTestButtons = [];
    private readonly List<(Border Row, SwitchBox Toggle)> toggleOptionRows = [];
    private readonly List<StateRadio> transportRows = [];
    private readonly List<AccentSwatch> swatches = [];
    private readonly List<StateRadio> regionOptions = [];

    private SettingsViewState state = new();
    private string? revealedAccountNumber;
    private FrameworkElement? activeSubpane;
    private long spyLockUntil;
    private bool rendering;
    private Storyboard? motion;
    private Grid? lockdownHint;

    public SettingsView()
    {
        InitializeComponent();
       
        Visibility = Visibility.Collapsed;
        navItems = SettingsNavItems.Children.OfType<NavItem>().ToList();
        foreach (var row in Descendants(SettingsPaneContent).OfType<ToggleRow>())
        {
            rows[row.SwitchName] = row;
            row.Switch.Click += (_, _) => OnToggle(row.SwitchName, row.Switch.IsChecked == true);
        }

        BuildTransportOptions();
        BuildHubMethodRows();
        BuildAccentSwatches();
        BuildRegionStyleOptions();
        BuildSelects();
        BuildSplitHints();
        rows["PanicWipeToggle"].Hint = Strings.T("settings.panic.enable.hint", "keys", PanicChordLabel());
        AccountNumberValue.Text = Mask;
        Wire();

        // [dir="rtl"] .settings-field-input: numerals stay LTR, aligned to the right.
        if (Strings.IsRtl)
        {
            foreach (var input in new[] { CustomDnsInput, WireguardMtuInput, SplitTunnelCidrsInput })
            {
                input.FlowDirection = FlowDirection.LeftToRight;
                input.TextAlignment = TextAlignment.Right;
            }
        }

        ThemeManager.Changed += () => SetAppearanceSummary();
        Loaded += (_, _) => ApplyPreview();
    }

    /// <summary>A control's value changed: its element id and the new value.</summary>
    public event Action<string, object?>? Changed;

    /// <summary>A button was pressed: its element id (LogoutBtn, CheckUpdatesBtn, HubDirectIpTestBtn, …).</summary>
    public event Action<string>? Clicked;

    /// <summary>The region list style changed (Settings → Appearance).</summary>
    public event Action<string>? RegionStyleChanged;

    public bool IsOpen => Visibility == Visibility.Visible;

    /// <summary>
    /// Run by the presenter: opening, closing and the pickers follow the
    /// element tree (<see cref="ShowSubpane"/>), and the controls only report.
    /// </summary>
    public bool Driven { get; set; }

    private void Local(Action action)
    {
        if (!Driven)
        {
            action();
        }
    }

    /// <summary>The picker whose pane the presenter shows (transportPane, provisioningPane, splitTunnelPane), or none.</summary>
    public void ShowSubpane(string? paneId)
    {
        FrameworkElement? pane = paneId switch
        {
            "transportPane" => TransportPane,
            "provisioningPane" => ProvisioningPane,
            "splitTunnelPane" => SplitTunnelPane,
            _ => null,
        };
        if (pane == activeSubpane)
        {
            return;
        }
        if (pane is null)
        {
            CloseSubpane(true);
        }
        else
        {
            OpenSubpane(pane);
        }
    }

    // ── Building the repeated rows ─────────────────────────────

    /// <summary>renderTransportOptions: one radio row per method, with its explanation.</summary>
    private void BuildTransportOptions()
    {
        foreach (var value in Transports)
        {
            var copy = new StackPanel { Tag = "option-copy" };
            copy.Children.Add(OptionTitle(Strings.T("settings.transport." + value)));
            copy.Children.Add(new TextBlock
            {
                Tag = "option-desc",
                Text = Strings.T($"settings.transport.{value}.desc"),
                Style = (Style)Application.Current.Resources["ToggleHintText"],
            });
            var row = new StateRadio
            {
                Tag = "option-row:" + value,
                GroupName = "transport",
                Content = copy,
                Style = (Style)Application.Current.Resources["OptionRadio"],
            };
            row.Click += (_, _) => SelectTransport(value);
            transportRows.Add(row);
            TransportOptions.Children.Add(row);
        }
    }

    private static TextBlock OptionTitle(string text) => new TextBlock()
    {
        Tag = "option-title",
        Text = text,
        FontFamily = (FontFamily)Application.Current.Resources["BodyFont"],
        FontSize = 13.6,
        FontWeight = Microsoft.UI.Text.FontWeights.SemiBold,
        LineHeight = 18,
        LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
        TextWrapping = TextWrapping.Wrap,
    }.WithThemeForeground("TextPrimary");

    /// <summary>The provisioning methods and the dead drop: .option-row.option-row-toggle.</summary>
    private void BuildHubMethodRows()
    {
        foreach (var method in HubMethodNames)
        {
            var id = "Hub" + char.ToUpperInvariant(method[0]) + method[1..];
            var (titleKey, hintKey) = HubMethodKeys[method];
            HubMethodList.Children.Add(ToggleOptionRow(method, id, titleKey, hintKey, true));
        }
        DeadDropList.Children.Add(ToggleOptionRow(null, "DeadDrop", "settings.provisioning.deadDrop.title",
            "settings.provisioning.deadDrop.hint", false));
    }

    /// <summary>
    /// padding 10px 12px, gap 12px, a hairline (accent while switched on),
    /// radius 12px, bg-surface (bg-elevated on hover). The copy holds the
    /// title line (title, and the IN USE badge), the description and the
    /// test result, which keeps its 4px margin even when empty.
    /// </summary>
    private Border ToggleOptionRow(string? method, string id, string titleKey, string hintKey, bool testable)
    {
        var grid = new Grid { ColumnSpacing = 12 };
        grid.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        grid.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        // A column for the Test button only where there is one: an empty
        // column would still take the 12px gap.
        if (testable && method is not null)
        {
            grid.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        }

        var copy = new StackPanel { Tag = "option-copy", VerticalAlignment = VerticalAlignment.Center };
        var titleLine = new StackPanel { Tag = "option-title-line", Orientation = Orientation.Horizontal, Spacing = 6 };
        var title = OptionTitle(Strings.T(titleKey));
        title.TextWrapping = TextWrapping.NoWrap;
        titleLine.Children.Add(title);
        copy.Children.Add(titleLine);
        copy.Children.Add(new TextBlock
        {
            Tag = "option-desc",
            Text = Strings.T(hintKey),
            Style = (Style)Application.Current.Resources["ToggleHintText"],
        });
        grid.Children.Add(copy);

        var toggle = new SwitchBox
        {
            Name = id + "Toggle",
            Style = (Style)Application.Current.Resources["SwitchBoxStyle"],
            VerticalAlignment = VerticalAlignment.Center,
        };
        Grid.SetColumn(toggle, grid.ColumnDefinitions.Count - 1);
        grid.Children.Add(toggle);

        if (method is not null)
        {
            // .hub-badge: padding 1px 6px, pill, accent on accent-glow, 0.66rem/600, 0.02em, uppercase.
            var badgeText = new TextBlock
            {
                Text = Strings.Upper(Strings.T("settings.provisioning.inUse")),
                FontFamily = (FontFamily)Application.Current.Resources["BodyFont"],
                FontSize = 10.56,
                FontWeight = Microsoft.UI.Text.FontWeights.SemiBold,
                CharacterSpacing = 20,
                LineHeight = 14,
                LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
                Foreground = (Brush)Application.Current.Resources["Accent"],
                Margin = new Thickness(0, 0, 0.21, 0),
            };
            var badge = new Border
            {
                Name = id + "Badge",
                Padding = new Thickness(6, 1, 6, 1),
                CornerRadius = new CornerRadius(8),
                Background = (Brush)Application.Current.Resources["AccentGlow"],
                VerticalAlignment = VerticalAlignment.Center,
                Child = badgeText,
                Visibility = Visibility.Collapsed,
            };
            titleLine.Children.Add(badge);
            hubBadges[method] = badge;

            // .hub-test-result: display block, margin-top 4px, 0.75rem muted.
            var result = new TextBlock
            {
                Name = id + "Result",
                Margin = new Thickness(0, 4, 0, 0),
                FontFamily = (FontFamily)Application.Current.Resources["BodyFont"],
                FontSize = 12,
                LineHeight = 16,
                LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
                TextWrapping = TextWrapping.Wrap,
                Visibility = Visibility.Collapsed,
            }.WithThemeForeground("TextMuted");
            copy.Children.Add(result);
            copy.Padding = new Thickness(0, 0, 0, 4);
            hubResults[method] = result;
            hubToggles[method] = toggle;
        }

        if (testable && method is not null)
        {
            var test = new Button
            {
                Name = id + "TestBtn",
                Content = Strings.T("settings.provisioning.test"),
                Style = (Style)Application.Current.Resources["HubTestButton"],
            };
            Grid.SetColumn(test, 1);
            grid.Children.Add(test);
            hubTestButtons[method] = test;
            test.Click += (_, _) => Clicked?.Invoke(test.Name);
        }

        var row = new Border
        {
            Tag = method is null ? "option-row-toggle" : "hub-method-row:" + method,
            Padding = new Thickness(12, 10, 12, 10),
            BorderThickness = new Thickness(1),
            CornerRadius = new CornerRadius(12),
            Child = grid,
            BackgroundTransition = new BrushTransition { Duration = TimeSpan.FromMilliseconds(140) },
        };
        var hover = false;
        void Paint()
        {
            row.Background = new SolidColorBrush(ThemeManager.Token(hover ? "BgElevated" : "BgSurface"));
            // .option-row-toggle:has(.toggle-switch:checked) { border-color: accent }
            row.BorderBrush = toggle.IsChecked == true
                ? (Brush)Application.Current.Resources["Accent"]
                : new SolidColorBrush(ThemeManager.Token("BorderSubtle"));
        }
        row.PointerEntered += (_, _) => { hover = true; Paint(); };
        row.PointerExited += (_, _) => { hover = false; Paint(); };
        row.ActualThemeChanged += (_, _) => Paint();
        toggle.Checked += (_, _) => Paint();
        toggle.Unchecked += (_, _) => Paint();
        toggle.Click += (_, _) => OnToggle(toggle.Name, toggle.IsChecked == true);
        // The title is a <label for> the switch.
        title.Tapped += (_, _) =>
        {
            if (toggle.IsEnabled)
            {
                toggle.IsChecked = toggle.IsChecked != true;
                toggle.Focus(FocusState.Pointer);
                OnToggle(toggle.Name, toggle.IsChecked == true);
            }
        };
        Paint();
        toggleOptionRows.Add((row, toggle));
        return row;
    }

    /// <summary>initAccentPicker: one swatch per accent, in ACCENT_THEMES order.</summary>
    private void BuildAccentSwatches()
    {
        foreach (var name in AccentNames)
        {
            var swatch = new AccentSwatch
            {
                Tag = "accent-swatch:" + name,
                Accent = name,
                Background = new SolidColorBrush(ThemeManager.AccentThemes[name].Rgb),
                Style = (Style)Application.Current.Resources["AccentSwatchStyle"],
            };
            var label = Strings.T("settings.appearance.color." + name);
            ToolTipService.SetToolTip(swatch, label);
            Microsoft.UI.Xaml.Automation.AutomationProperties.SetName(swatch, label);
            swatch.Click += (_, _) =>
            {
                ThemeManager.SetAccent(name);
                Changed?.Invoke("AccentSwatches", name);
            };
            swatches.Add(swatch);
            AccentSwatches.Children.Add(swatch);
        }
    }

    /// <summary>initRegionStylePicker: four columns (auto-fill, minmax(78px, 1fr) in 346px).</summary>
    private void BuildRegionStyleOptions()
    {
        const int columns = 4;
        for (var c = 0; c < columns; c++)
        {
            RegionStyleOptions.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        }
        for (var i = 0; i < RegionStyles.Length; i++)
        {
            var style = RegionStyles[i];
            if (i % columns == 0)
            {
                RegionStyleOptions.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            }
            var content = new StackPanel { Spacing = 6, HorizontalAlignment = HorizontalAlignment.Center };
            content.Children.Add(new VectorIcon
            {
                Width = 40,
                Height = 28,
                FlowDirection = FlowDirection.LeftToRight,
                Markup = "<svg viewBox=\"0 0 40 28\" fill=\"none\" stroke=\"currentColor\" stroke-width=\"1.4\" stroke-linecap=\"round\">"
                    + RegionGlyphs[style] + "</svg>",
            });
            content.Children.Add(new TextBlock
            {
                Tag = "region-style-name",
                Text = Strings.T("settings.appearance.regionStyle." + style),
                FontFamily = (FontFamily)Application.Current.Resources["BodyFont"],
                FontSize = 11.2,
                FontWeight = Microsoft.UI.Text.FontWeights.SemiBold,
                LineHeight = 15,
                LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
                TextAlignment = TextAlignment.Center,
                HorizontalAlignment = HorizontalAlignment.Center,
            }.WithThemeForeground("TextPrimary"));
            var option = new StateRadio
            {
                Tag = "region-style-option:" + style,
                GroupName = "regionStyle",
                Content = content,
                Style = (Style)Application.Current.Resources["RegionStyleOptionStyle"],
            };
            option.Click += (_, _) => ApplyRegionStyle(style, true);
            Grid.SetRow(option, i / columns);
            Grid.SetColumn(option, i % columns);
            regionOptions.Add(option);
            RegionStyleOptions.Children.Add(option);
        }
    }

    private void BuildSelects()
    {
        DnsPresetSelect.SetOptions(DnsPresets.Select(p => (p, Strings.T("settings.network.dns.provider." + p))));
        var languages = new List<(string, string)> { ("system", Strings.T("settings.language.system")) };
        languages.AddRange(Strings.Locales().Select(l => (l.Code, l.NativeName)));
        LanguageSelect.SetOptions(languages);
    }

    private void BuildSplitHints()
    {
        SplitTunnelSectionHints.Children.Add(HintItem(Strings.T("settings.splitTunnel.hint.dns"), null));
        lockdownHint = HintItem(Strings.T("settings.splitTunnel.hint.lockdown"), "SplitTunnelLockdownHint");
        SplitTunnelSectionHints.Children.Add(lockdownHint);
        SplitTunnelPaneHints.Children.Add(HintItem(Strings.T("settings.splitTunnel.hint.restart"), null));
        SplitTunnelPaneHints.Children.Add(HintItem(Strings.T("settings.splitTunnel.hint.children"), null));
    }

    /// <summary>.split-hints li: padding-inline-start 12px, a 4px dot 2px in and 0.62em down.</summary>
    private static Grid HintItem(string text, string? name)
    {
        var li = new Grid { Tag = "split-hint" };
        if (name is not null)
        {
            li.Name = name;
        }
        var dot = new Ellipse
        {
            Width = 4,
            Height = 4,
            Margin = new Thickness(2, 7.44, 0, 0),
            HorizontalAlignment = HorizontalAlignment.Left,
            VerticalAlignment = VerticalAlignment.Top,
        };
        var label = new TextBlock
        {
            Text = text,
            Margin = new Thickness(12, 0, 0, 0),
            Style = (Style)Application.Current.Resources["SplitHintText"],
        };
        dot.Fill = label.Foreground;
        label.RegisterPropertyChangedCallback(TextBlock.ForegroundProperty, (_, _) => dot.Fill = label.Foreground);
        li.Children.Add(dot);
        li.Children.Add(label);
        return li;
    }

    // ── Wiring ─────────────────────────────────────────────────

    private void Wire()
    {
        SettingsOverlayCloseBtn.Click += (_, _) => Local(Close);
        foreach (var item in navItems)
        {
            item.Click += (_, _) => JumpTo(item);
        }
        SettingsPane.ViewChanged += (_, _) => SyncNav();
        SettingsPane.SizeChanged += (_, _) => SizeTail();
        TransportPickerBtn.Click += (_, _) => Local(() => OpenSubpane(TransportPane));
        ProvisioningPickerBtn.Click += (_, _) => Local(() => OpenSubpane(ProvisioningPane));
        SplitTunnelPickerBtn.Click += (_, _) => Local(() => OpenSubpane(SplitTunnelPane));
        TransportBackBtn.Click += (_, _) => Local(() => CloseSubpane(true));
        ProvisioningBackBtn.Click += (_, _) => Local(() => CloseSubpane(true));
        SplitTunnelBackBtn.Click += (_, _) => Local(() => CloseSubpane(true));
        SettingsOverlay.KeyDown += OnKeyDown;

        DnsPresetSelect.SelectionChanged += value =>
        {
            CustomDnsField.Visibility = value == "custom" ? Visibility.Visible : Visibility.Collapsed;
            state = state with { DnsPresetSelect = value };
            Summaries();
            Changed?.Invoke("DnsPresetSelect", value);
        };
        LanguageSelect.SelectionChanged += value =>
        {
            state = state with { LanguageSelect = value };
            LanguageRestartHint.Visibility = Visibility.Visible;
            Summaries();
            Changed?.Invoke("LanguageSelect", value);
        };
        WireguardMtuInput.LostFocus += (_, _) => Changed?.Invoke("WireguardMtuInput", WireguardMtuInput.Text);
        CustomDnsInput.LostFocus += (_, _) => Changed?.Invoke("CustomDnsInput", CustomDnsInput.Text);
        SplitTunnelCidrsInput.LostFocus += (_, _) => Changed?.Invoke("SplitTunnelCidrsInput", SplitTunnelCidrsInput.Text);
        SplitTunnelSearch.TextChanged += (_, _) => Changed?.Invoke("SplitTunnelSearch", SplitTunnelSearch.Text);
        foreach (var input in new[] { WireguardMtuInput, CustomDnsInput, SplitTunnelCidrsInput })
        {
            input.KeyDown += (_, e) =>
            {
                if (e.Key == Windows.System.VirtualKey.Enter)
                {
                    Changed?.Invoke(input.Name, input.Text);
                }
            };
        }

        AccountNumberToggleBtn.Click += (_, _) =>
        {
            if (revealedAccountNumber is not null)
            {
                HideAccountNumber();
            }
            else
            {
                Clicked?.Invoke(AccountNumberToggleBtn.Name);
            }
        };
        foreach (var button in new[]
                 {
                     MenuDevicesBtn, LogoutBtn, ManageSubLink, AccountBrowserGetNumberBtn, AccountNumberCopyBtn,
                     SettingsSendDiagnosticsBtn, CheckUpdatesBtn, SplitTunnelRetryBtn, SplitTunnelTurnOnBtn, SplitTunnelBrowseBtn,
                 })
        {
            button.Click += (_, _) => Clicked?.Invoke(button.Name);
        }
    }

    private void OnToggle(string id, bool on)
    {
        if (rendering)
        {
            return;
        }
        state = id switch
        {
            "TransportRaceToggle" => state with { TransportRaceToggle = on },
            "GamingModeToggle" => state with { GamingModeToggle = on },
            "AllowLanToggle" => state with { AllowLanToggle = on },
            "PostQuantumToggle" => state with { PostQuantumToggle = on },
            "SplitTunnelToggle" => state with { SplitTunnelToggle = on },
            "LaunchAtStartupToggle" => state with { LaunchAtStartupToggle = on },
            "AutoConnectToggle" => state with { AutoConnectToggle = on },
            "LockdownToggle" => state with { LockdownToggle = on },
            "NotificationsToggle" => state with { NotificationsToggle = on },
            "PanicWipeToggle" => state with { PanicWipeToggle = on },
            "HubInTunnelToggle" => state with { HubInTunnelToggle = on },
            "ShowInDockToggle" => state with { ShowInDockToggle = on },
            "DeadDropToggle" => state with { DeadDropToggle = on },
            _ when id.StartsWith("Hub", StringComparison.Ordinal) && id.EndsWith("Toggle", StringComparison.Ordinal) =>
                state with { HubMethodList = HubMethodsWith(id, on) },
            _ => state,
        };
        // renderHubMethods: the last method left on is locked on.
        if (id.StartsWith("Hub", StringComparison.Ordinal) && id != "HubInTunnelToggle")
        {
            RenderHubMethods();
        }
        Summaries();
        Changed?.Invoke(id, on);
    }

    private Dictionary<string, bool> HubMethodsWith(string id, bool on)
    {
        var methods = new Dictionary<string, bool>(state.HubMethodList);
        foreach (var (name, toggle) in hubToggles)
        {
            if (toggle.Name == id)
            {
                methods[name] = on;
            }
        }
        return methods;
    }

    private void OnKeyDown(object sender, KeyRoutedEventArgs e)
    {
        // Driven: Escape goes on to the presenter, which closes what index.ts would.
        if (e.Key != Windows.System.VirtualKey.Escape || Driven)
        {
            return;
        }
        e.Handled = true;
        // A picker filling the pane is a layer of its own: back out of it first.
        if (activeSubpane is not null)
        {
            CloseSubpane(true);
        }
        else
        {
            Close();
        }
    }

    // ── Rendering ──────────────────────────────────────────────

    public void Render(SettingsViewState s)
    {
        state = s;
        rendering = true;
        try
        {
            // Signed out, the account rows have nothing to act on.
            SettingsAccountActions.Visibility = s.SettingsAccountBar ? Visibility.Visible : Visibility.Collapsed;
            SettingsAccountBar.Visibility = s.SettingsAccountBar ? Visibility.Visible : Visibility.Collapsed;
            MenuDevicesBtn.Visibility = s.MenuDevicesBtn ? Visibility.Visible : Visibility.Collapsed;
            AccountBrowserNotice.Visibility = s.AccountBrowserNotice ? Visibility.Visible : Visibility.Collapsed;
            AccountNumberField.Visibility = s.AccountBrowserNotice ? Visibility.Collapsed : Visibility.Visible;
            AccountSubscription.Text = s.AccountSubscription;
            AccountSubscription.Foreground = s.AccountSubscriptionWarn
                ? (Brush)Application.Current.Resources["Warning"]
                : new SolidColorBrush(ThemeManager.Token("TextSecondary"));

            foreach (var row in transportRows)
            {
                row.IsChecked = (string)row.Tag == "option-row:" + s.TransportOptions;
            }
            rows["TransportRaceToggle"].IsOn = s.TransportRaceToggle;
            rows["GamingModeToggle"].IsOn = s.GamingModeToggle;

            RenderHubMethods();
            foreach (var (name, badge) in hubBadges)
            {
                badge.Visibility = s.HubBadge == name ? Visibility.Visible : Visibility.Collapsed;
            }
            HubActiveDot.Fill = s.HubBadge is not null
                ? (Brush)Application.Current.Resources["Accent"]
                : new SolidColorBrush(ThemeManager.Token("TextMuted"));
            HubActiveText.Text = s.HubActiveText ?? HubActiveLine(s);
            foreach (var (_, toggle) in toggleOptionRows.Where(r => r.Toggle.Name == "DeadDropToggle"))
            {
                toggle.IsChecked = s.DeadDropToggle;
            }

            rows["AllowLanToggle"].IsOn = s.AllowLanToggle;
            rows["PostQuantumToggle"].IsOn = s.PostQuantumToggle;
            DnsPresetSelect.SelectedValue = s.DnsPresetSelect;
            CustomDnsField.Visibility = s.DnsPresetSelect == "custom" ? Visibility.Visible : Visibility.Collapsed;
            CustomDnsInput.Text = s.CustomDnsInput;
            WireguardMtuInput.Text = s.WireguardMtuInput;

            RenderSplit(s);

            rows["LaunchAtStartupToggle"].IsOn = s.LaunchAtStartupToggle;
            rows["AutoConnectToggle"].IsOn = s.AutoConnectToggle;
            rows["LockdownToggle"].IsOn = s.LockdownToggle;
            rows["NotificationsToggle"].IsOn = s.NotificationsToggle;
            rows["PanicWipeToggle"].IsOn = s.PanicWipeToggle;
            rows["HubInTunnelToggle"].IsOn = s.HubInTunnelToggle;
            rows["ShowInDockToggle"].IsOn = s.ShowInDockToggle;
            SettingsNavDeveloper.Visibility = s.SecDeveloper ? Visibility.Visible : Visibility.Collapsed;
            SecDeveloper.Visibility = s.SecDeveloper ? Visibility.Visible : Visibility.Collapsed;

            LanguageSelect.SelectedValue = s.LanguageSelect;
            ApplyRegionStyle(s.RegionStyleOptions, false);
            foreach (var swatch in swatches)
            {
                swatch.IsChecked = swatch.Accent == ThemeManager.Accent;
            }
            NavValue("SettingsVersion", s.SettingsVersion);
        }
        finally
        {
            rendering = false;
        }
        Summaries();
    }

    /// <summary>renderHubMethods: mirror the switches, and lock the last one left on.</summary>
    private void RenderHubMethods()
    {
        var enabled = HubMethodNames.Count(m => state.HubMethodList.GetValueOrDefault(m));
        foreach (var (name, toggle) in hubToggles)
        {
            var on = state.HubMethodList.GetValueOrDefault(name);
            toggle.IsChecked = on;
            toggle.IsEnabled = !(enabled == 1 && on);
            ToolTipService.SetToolTip(toggle, toggle.IsEnabled ? null : Strings.T("settings.provisioning.lastMethod"));
        }
    }

    /// <summary>hubStatusText.ts hubActiveText, without the presenter's detail.</summary>
    private static string HubActiveLine(SettingsViewState s) =>
        s.HubBadge is not null && HubMethodKeys.TryGetValue(s.HubBadge, out var keys)
            ? Strings.T("settings.provisioning.active.using", "method", Strings.T(keys.Title))
            : Strings.T("settings.provisioning.active.none");

    /// <summary>renderSplitSection: the section's state line, or its controls.</summary>
    private void RenderSplit(SettingsViewState s)
    {
        var loaded = s.SplitTunnelState == "loaded";
        SplitTunnelState.Visibility = loaded ? Visibility.Collapsed : Visibility.Visible;
        SplitTunnelStateText.Text = s.SplitTunnelState switch
        {
            "unreachable" => Strings.T("settings.splitTunnel.unreachable"),
            "unsupported" => Strings.T("settings.splitTunnel.unsupported"),
            "loaded" => "",
            _ => Strings.T("common.loading"),
        };
        SplitTunnelStateText.Foreground = s.SplitTunnelState == "unreachable"
            ? (Brush)Application.Current.Resources["Warning"]
            : new SolidColorBrush(ThemeManager.Token("TextSecondary"));
        SplitTunnelRetryBtn.Visibility = s.SplitTunnelState == "unreachable" ? Visibility.Visible : Visibility.Collapsed;
        SplitTunnelControls.Visibility = s.SplitTunnelState == "unsupported" ? Visibility.Collapsed : Visibility.Visible;
        SplitTunnelControls.Opacity = s.SplitTunnelState == "loading" ? 0.6 : 1;
        rows["SplitTunnelToggle"].Switch.IsEnabled = loaded;
        SplitTunnelPickerBtn.IsEnabled = loaded;
        SplitTunnelCidrsInput.IsEnabled = loaded;
        SplitTunnelBrowseBtn.IsEnabled = loaded;
        if (loaded)
        {
            rows["SplitTunnelToggle"].IsOn = s.SplitTunnelToggle;
            SplitTunnelCidrsInput.Text = s.SplitTunnelCidrsInput;
        }
    }

    /// <summary>
    /// updateSettingsSummaries: each rail row carries its section's current
    /// value, so the state reads without opening anything.
    /// </summary>
    private void Summaries()
    {
        var off = Strings.T("settings.summary.off");
        var s = state;

        var provisioning = HubMethodNames.Where(m => s.HubMethodList.GetValueOrDefault(m)).Select(m => Strings.T(HubMethodKeys[m].Title)).ToList();
        var provisioningSummary = provisioning.Count > 0 ? string.Join(" · ", provisioning) : off;
        NavValue("SetProvisioningValue", provisioningSummary);
        ProvisioningPickerValue.Text = provisioningSummary;

        var transport = Strings.T("settings.transport." + s.TransportOptions);
        NavValue("SetTransportValue", transport);
        TransportPickerValue.Text = transport;
        // Only Automatic has a cascade to race; gaming mode is Tectonic's.
        rows["TransportRaceToggle"].Applies = s.TransportOptions == "auto";
        rows["GamingModeToggle"].Applies = s.TransportOptions is "auto" or "tectonic";

        var network = new List<string> { $"MTU {(string.IsNullOrEmpty(WireguardMtuInput.Text) ? "1380" : WireguardMtuInput.Text)}" };
        if (s.DnsPresetSelect != "automatic")
        {
            network.Add(DnsPresetSelect.SelectedLabel);
        }
        if (s.AllowLanToggle)
        {
            network.Add(Strings.T("settings.network.allowLan.title"));
        }
        if (s.PostQuantumToggle)
        {
            // The badge, not the title: the full name overflows the nav summary line.
            network.Add(Strings.T("hero.postQuantumBadge"));
        }
        NavValue("SetNetworkValue", string.Join(" · ", network));

        // splitTunnelView.ts splitRailSummary / splitPickerSummary.
        NavValue("SetSplitTunnelValue", s.SplitTunnelState switch
        {
            "unsupported" => Strings.T("settings.splitTunnel.summary.unavailable"),
            "loaded" when !s.SplitTunnelToggle => off,
            "loaded" => SplitParts(s),
            _ => "",
        });
        SplitTunnelPickerValue.Text = s.SplitTunnelState switch
        {
            "loaded" => s.SplitTunnelList > 0
                ? Strings.T("settings.splitTunnel.summary.apps", "count", s.SplitTunnelList)
                : Strings.T("settings.splitTunnel.apps.none"),
            "loading" => Strings.T("common.loading"),
            _ => Strings.T("common.dash"),
        };
        if (lockdownHint is not null)
        {
            lockdownHint.Visibility = s.LockdownToggle ? Visibility.Visible : Visibility.Collapsed;
        }

        var startup = new List<string>();
        if (s.LaunchAtStartupToggle)
        {
            startup.Add(Strings.T("settings.startup.launch.title"));
        }
        if (s.AutoConnectToggle)
        {
            startup.Add(Strings.T("settings.startup.autoConnect.title"));
        }
        if (s.LockdownToggle)
        {
            startup.Add(Strings.T("settings.startup.lockdown.title"));
        }
        NavValue("SetStartupValue", startup.Count > 0 ? string.Join(" · ", startup) : off);
        NavValue("SetNotificationsValue", s.NotificationsToggle ? Strings.T("settings.notifications.status.title") : off);
        NavValue("SetPanicValue", s.PanicWipeToggle ? Strings.T("settings.panic.enable.title") : off);
        NavValue("SetDeveloperValue", s.HubInTunnelToggle ? Strings.T("settings.developer.hubInTunnel.title") : off);
        NavValue("SetLanguageValue", LanguageSelect.SelectedLabel);
        SetAppearanceSummary();

        foreach (var (id, text) in new[]
                 {
                     ("SetTransportValue", s.SetTransportValue), ("SetProvisioningValue", s.SetProvisioningValue),
                     ("SetNetworkValue", s.SetNetworkValue), ("SetSplitTunnelValue", s.SetSplitTunnelValue),
                     ("SetStartupValue", s.SetStartupValue), ("SetNotificationsValue", s.SetNotificationsValue),
                     ("SetPanicValue", s.SetPanicValue), ("SetLanguageValue", s.SetLanguageValue),
                     ("SetAppearanceValue", s.SetAppearanceValue), ("SetDeveloperValue", s.SetDeveloperValue),
                 })
        {
            if (text is not null)
            {
                NavValue(id, text);
            }
        }
        TransportPickerValue.Text = s.TransportPickerValue ?? TransportPickerValue.Text;
        ProvisioningPickerValue.Text = s.ProvisioningPickerValue ?? ProvisioningPickerValue.Text;
        SplitTunnelPickerValue.Text = s.SplitTunnelPickerValue ?? SplitTunnelPickerValue.Text;
    }

    private static string SplitParts(SettingsViewState s)
    {
        var parts = new List<string>();
        if (s.SplitTunnelList > 0)
        {
            parts.Add(Strings.T("settings.splitTunnel.summary.apps", "count", s.SplitTunnelList));
        }
        var ranges = s.SplitTunnelCidrsInput.Split(',', StringSplitOptions.RemoveEmptyEntries | StringSplitOptions.TrimEntries).Length;
        if (ranges > 0)
        {
            parts.Add(Strings.T("settings.splitTunnel.summary.ranges", "count", ranges));
        }
        return parts.Count > 0 ? string.Join(" · ", parts) : Strings.T("settings.splitTunnel.summary.empty");
    }

    // appearanceSummary(): "Terra · Tiles".
    private void SetAppearanceSummary()
    {
        NavValue("SetAppearanceValue",
            $"{Strings.T("settings.appearance.color." + ThemeManager.Accent)} · {Strings.T("settings.appearance.regionStyle." + state.RegionStyleOptions)}");
        foreach (var swatch in swatches)
        {
            swatch.IsChecked = swatch.Accent == ThemeManager.Accent;
        }
    }

    private void NavValue(string valueName, string text)
    {
        foreach (var item in navItems.Where(i => i.ValueName == valueName))
        {
            item.Value = text;
        }
    }

    private void ApplyRegionStyle(string style, bool user)
    {
        state = state with { RegionStyleOptions = style };
        foreach (var option in regionOptions)
        {
            option.IsChecked = (string)option.Tag == "region-style-option:" + style;
        }
        SetAppearanceSummary();
        if (user)
        {
            RegionStyleChanged?.Invoke(style);
            Changed?.Invoke("RegionStyleOptions", style);
        }
    }

    private void SelectTransport(string value)
    {
        if (state.TransportOptions == value)
        {
            return;
        }
        state = state with { TransportOptions = value };
        Summaries();
        Changed?.Invoke("PreferredTransportSelect", value);
    }

    // ── Account number ─────────────────────────────────────────

    /// <summary>revealAccountNumber: shown on demand only, with a copy button.</summary>
    public void RevealAccountNumber(string number)
    {
        revealedAccountNumber = number;
        AccountNumberValue.Text = number;
        // .settings-field-value.revealed: text-primary, wrapping.
        AccountNumberValue.Foreground = new SolidColorBrush(ThemeManager.Token("TextPrimary"));
        AccountNumberValue.TextWrapping = TextWrapping.Wrap;
        AccountNumberToggleBtn.Content = Strings.T("settings.account.hide");
        AccountNumberCopyBtn.Visibility = Visibility.Visible;
    }

    public void HideAccountNumber()
    {
        revealedAccountNumber = null;
        AccountNumberValue.Text = Mask;
        AccountNumberValue.ClearValue(TextBlock.ForegroundProperty);
        AccountNumberValue.Style = (Style)Application.Current.Resources["ActionValueText"];
        AccountNumberValue.TextWrapping = TextWrapping.NoWrap;
        AccountNumberToggleBtn.Content = Strings.T("settings.account.show");
        AccountNumberCopyBtn.Visibility = Visibility.Collapsed;
        AccountNumberCopiedIcon.Visibility = Visibility.Collapsed;
        AccountNumberCopyIcon.Visibility = Visibility.Visible;
    }

    // ── Open, close, the nav and the scroll spy ────────────────

    /// <summary>
    /// openSettings: always on the section list, scrolled to the top. Focus
    /// moves to the close button; it shows its ring only when the overlay
    /// was opened from the keyboard (focus-visible).
    /// </summary>
    public void Open(bool animate = true, FocusState focus = FocusState.Pointer)
    {
        CloseSubpane(false);
        Visibility = Visibility.Visible;
        SettingsPane.ChangeView(null, 0, null, true);
        spyLockUntil = 0;
        UpdateLayout();
        SizeTail();
        SyncNav();
        Animate(true, animate);
        // activateOverlay: focus moves to the first button inside.
        SettingsOverlayCloseBtn.Focus(focus);
    }

    public void Close()
    {
        // Closing what never opened would leave the slide mid-state, and the
        // next animated open would not show.
        if (Visibility != Visibility.Visible)
        {
            return;
        }
        HideAccountNumber();
        Animate(false, true);
    }

    /// <summary>
    /// .settings-overlay: opacity and translateX(100%) over 250ms ease, from
    /// the reading direction's end (the mirrored flow takes care of RTL).
    /// </summary>
    private void Animate(bool open, bool animate)
    {
        motion?.Stop();
        var width = ActualWidth > 0 ? ActualWidth : 640;
        var (fromX, toX) = open ? (Slide.X == 0 && !animate ? 0 : width, 0.0) : (Slide.X, width);
        var (fromO, toO) = open ? (animate ? 0.0 : 1.0, 1.0) : (SettingsOverlay.Opacity, 0.0);
        if (!animate)
        {
            Slide.X = toX;
            SettingsOverlay.Opacity = toO;
            if (!open)
            {
                Visibility = Visibility.Collapsed;
            }
            return;
        }
        Slide.X = fromX;
        SettingsOverlay.Opacity = fromO;
        motion = Motion.Curve(Slide, "X", fromX, toX, 250, Motion.Ease);
        var fade = Motion.Curve(SettingsOverlay, "Opacity", fromO, toO, 250, Motion.Ease);
        foreach (var child in fade.Children.ToList())
        {
            fade.Children.Remove(child);
            motion.Children.Add(child);
        }
        motion.Completed += (_, _) =>
        {
            Slide.X = toX;
            SettingsOverlay.Opacity = toO;
            if (!open)
            {
                Visibility = Visibility.Collapsed;
            }
        };
        motion.Begin();
    }

    private void JumpTo(NavItem item)
    {
        if (FindName(item.Target) is not FrameworkElement target)
        {
            return;
        }
        // The rail is also the way back out of a picker that took over the pane.
        CloseSubpane(false);
        MarkNav(item.Target);
        spyLockUntil = Environment.TickCount64 + 700;
        UpdateLayout();
        var y = target.TransformToVisual(SettingsPaneContent).TransformPoint(default).Y;
        SettingsPane.ChangeView(null, Math.Max(0, y - JumpGutter), null, false);
    }

    /// <summary>Opens the pane on a section, as a nav click does (preview: section=appearance).</summary>
    public void ShowSection(string section, bool animate)
    {
        var item = navItems.FirstOrDefault(i => string.Equals(i.Target, "Sec" + section, StringComparison.OrdinalIgnoreCase));
        if (item is null || FindName(item.Target) is not FrameworkElement target)
        {
            return;
        }
        MarkNav(item.Target);
        spyLockUntil = Environment.TickCount64 + 700;
        UpdateLayout();
        var y = target.TransformToVisual(SettingsPaneContent).TransformPoint(default).Y;
        SettingsPane.ChangeView(null, Math.Max(0, y - JumpGutter), null, !animate);
    }

    private void MarkNav(string target)
    {
        foreach (var item in navItems)
        {
            var active = item.Target == target;
            var was = item.IsChecked == true;
            item.IsChecked = active;
            if (active && !was)
            {
                RevealNavItem(item);
            }
        }
    }

    // The rail overflows at 640x440: keep the lit row in view
    // (scrollIntoView block: nearest; Chromium scrolls by whole pixels).
    private void RevealNavItem(NavItem item)
    {
        if (SettingsNav.ActualHeight <= 0)
        {
            return;
        }
        var top = item.TransformToVisual(SettingsNav).TransformPoint(default).Y;
        var bottom = top + item.ActualHeight;
        if (top < 0)
        {
            SettingsNav.ChangeView(null, Math.Round(SettingsNav.VerticalOffset + top), null, true);
        }
        else if (bottom > SettingsNav.ViewportHeight)
        {
            SettingsNav.ChangeView(null, Math.Round(SettingsNav.VerticalOffset + bottom - SettingsNav.ViewportHeight), null, true);
        }
    }

    /// <summary>syncSettingsNav: light whichever section sits at the top of the pane.</summary>
    private void SyncNav()
    {
        if (Environment.TickCount64 < spyLockUntil || activeSubpane is not null)
        {
            return;
        }
        var sections = navItems.Where(i => i.Visibility == Visibility.Visible)
            .Select(i => (Item: i, Section: FindName(i.Target) as FrameworkElement))
            .Where(p => p.Section is { Visibility: Visibility.Visible })
            .ToList();
        if (sections.Count == 0)
        {
            return;
        }
        var scroll = SettingsPane.VerticalOffset;
        if (scroll + SettingsPane.ViewportHeight >= SettingsPane.ExtentHeight - 4)
        {
            MarkNav(sections[^1].Item.Target);
            return;
        }
        var active = sections[0].Item;
        foreach (var (item, section) in sections)
        {
            var top = section!.TransformToVisual(SettingsPaneContent).TransformPoint(default).Y;
            if (top - scroll <= JumpGutter * 2)
            {
                active = item;
            }
        }
        MarkNav(active.Target);
    }

    /// <summary>sizeSettingsTail: room for the last section to scroll to the top.</summary>
    private void SizeTail()
    {
        var last = navItems.Where(i => i.Visibility == Visibility.Visible)
            .Select(i => FindName(i.Target) as FrameworkElement)
            .LastOrDefault(s => s is { Visibility: Visibility.Visible });
        if (last is null || SettingsPane.ViewportHeight <= 0)
        {
            return;
        }
        var room = SettingsPane.ViewportHeight - last.ActualHeight - JumpGutter * 2;
        var p = SettingsPaneContent.Padding;
        SettingsPaneContent.Padding = new Thickness(p.Left, p.Top, p.Right, Math.Max(24, room));
    }

    private void OpenSubpane(FrameworkElement pane)
    {
        SettingsPane.Visibility = Visibility.Collapsed;
        foreach (var other in new FrameworkElement[] { TransportPane, ProvisioningPane, SplitTunnelPane })
        {
            other.Visibility = other == pane ? Visibility.Visible : Visibility.Collapsed;
        }
        activeSubpane = pane;
        MarkNav(pane == TransportPane ? "SecTransport" : pane == ProvisioningPane ? "SecProvisioning" : "SecSplitTunnel");
        Control? focus = pane == TransportPane
            ? transportRows.FirstOrDefault(r => r.IsChecked == true)
            : pane == ProvisioningPane ? hubToggles.Values.FirstOrDefault() : SplitTunnelSearch;
        (focus ?? (pane == TransportPane ? TransportBackBtn : pane == ProvisioningPane ? ProvisioningBackBtn : SplitTunnelBackBtn))
            .Focus(FocusState.Programmatic);
    }

    private void CloseSubpane(bool restoreFocus)
    {
        var pane = activeSubpane;
        if (pane is null)
        {
            return;
        }
        pane.Visibility = Visibility.Collapsed;
        activeSubpane = null;
        SettingsPane.Visibility = Visibility.Visible;
        SyncNav();
        if (restoreFocus)
        {
            (pane == TransportPane ? TransportPickerBtn : pane == ProvisioningPane ? ProvisioningPickerBtn : SplitTunnelPickerBtn)
                .Focus(FocusState.Programmatic);
        }
    }

    // ── Preview ────────────────────────────────────────────────

    /// <summary>
    /// --preview: the state mock-bridge.js answers with (every hub method on,
    /// Direct IP in use, MTU 1280, no split-tunnel route, the rest off), then
    /// open=settings with section= or pane=, as oracle --eval clicks do.
    /// </summary>
    private void ApplyPreview()
    {
        if (Preview.Current is not { } preview || IsOpen)
        {
            return;
        }
        var q = preview.Query;
        var sub = q.GetValueOrDefault("sub") ?? "active";
        var (subscription, warn) = sub switch
        {
            "expired" => ($"{Strings.T("sub.expired")} —{FormatDate(new DateTime(2026, 10, 6))}", true),
            "none" => (Strings.T("sub.none"), false),
            _ => ($"{Strings.T("sub.renews")}{FormatDate(new DateTime(2026, 11, 6))}", false),
        };
        var authenticated = q.GetValueOrDefault("auth") != "0";
        Render(new SettingsViewState
        {
            SettingsAccountBar = authenticated,
            AccountBrowserNotice = q.GetValueOrDefault("signin") == "browser",
            AccountSubscription = subscription,
            AccountSubscriptionWarn = warn,
            TransportOptions = q.GetValueOrDefault("transport") ?? "auto",
            HubMethodList = HubMethodNames.ToDictionary(m => m, _ => true),
            HubBadge = "directIp",
            WireguardMtuInput = "1280",
            SplitTunnelState = "unsupported",
            LanguageSelect = q.GetValueOrDefault("lang") ?? "en",
            RegionStyleOptions = q.GetValueOrDefault("region") ?? "tiles",
            SecDeveloper = q.GetValueOrDefault("dev") == "1",
            SettingsVersion = "v" + (preview.State?.Version ?? "0.0.0-preview"),
        });
        if (q.GetValueOrDefault("open") != "settings")
        {
            return;
        }
        Open(false);
        if (q.GetValueOrDefault("pane") is { } pane)
        {
            OpenSubpane(pane switch
            {
                "provisioning" => ProvisioningPane,
                "splitTunnel" or "split" => SplitTunnelPane,
                _ => TransportPane,
            });
        }
        else if (q.GetValueOrDefault("section") is { } section)
        {
            ShowSection(section, false);
        }
    }

    // toLocaleDateString(locale, { year: "numeric", month: "short", day: "numeric" }), with a leading space.
    private static string FormatDate(DateTime date)
    {
        var culture = Strings.Locale switch
        {
            "en" => "en-US",
            "ar" => "ar-EG",
            "zh" => "zh-CN",
            "fa" => "fa-AF",
            var l => l,
        };
        try
        {
            var ci = CultureInfo.GetCultureInfo(culture);
            var pattern = Strings.Locale == "en" ? "MMM d, yyyy" : Strings.Locale == "zh" ? "yyyy年M月d日" : "d MMM yyyy";
            return " " + date.ToString(pattern, ci);
        }
        catch (CultureNotFoundException)
        {
            return " " + date.ToString("yyyy-MM-dd", CultureInfo.InvariantCulture);
        }
    }

    // panicChordLabel off macOS.
    private static string PanicChordLabel() => string.Join(" + ", "Ctrl", "Alt", "Shift", "F12");

    // ── Tree helpers ───────────────────────────────────────────

    /// <summary>An element by its id, including those built in code (the presenter's handle).</summary>
    public FrameworkElement? Element(string name) =>
        FindName(name) as FrameworkElement ?? Descendants(SettingsOverlay).OfType<FrameworkElement>().FirstOrDefault(e => e.Name == name);

    /// <summary>Walks panels, borders and content without needing templates applied.</summary>
    private static IEnumerable<DependencyObject> Descendants(DependencyObject root)
    {
        var stack = new Stack<DependencyObject>();
        stack.Push(root);
        while (stack.Count > 0)
        {
            var node = stack.Pop();
            yield return node;
            switch (node)
            {
                case Panel p:
                    foreach (var child in p.Children)
                    {
                        stack.Push(child);
                    }
                    break;
                case Border b when b.Child is not null:
                    stack.Push(b.Child);
                    break;
                case ContentControl c when c.Content is DependencyObject d:
                    stack.Push(d);
                    break;
            }
        }
    }
}
