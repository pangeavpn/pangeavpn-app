using System.Text.Json;
using Microsoft.UI;
using Microsoft.UI.Windowing;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using PangeaVPN.Controls;
using PangeaVPN.Core;
using PangeaVPN.Theme;
using Windows.Graphics;

namespace PangeaVPN;

/// <summary>Everything the main screen shows, as the renderer's DOM held it.</summary>
public sealed record MainViewState
{
    /// <summary>body[data-state] / .hero-card[data-state].</summary>
    public string State { get; init; } = "DISCONNECTED";
    public bool Offline { get; init; }
    public bool PostQuantum { get; init; }
    public string Detail { get; init; } = "";
    public string Session { get; init; } = "—";
    public string Down { get; init; } = "—";
    public string Up { get; init; } = "—";
    public string Via { get; init; } = "—";
    public IReadOnlyList<RegionRow> Regions { get; init; } = [];
    public string MoreCount { get; init; } = "";
    public bool MultihopVisible { get; init; } = true;
    public bool MultihopOn { get; init; }
    /// <summary>canRotate(): another server in the region to switch to, while connected.</summary>
    public bool CanRotate { get; init; }
    public bool ShowConnect { get; init; } = true;
    public bool ConnectEnabled { get; init; } = true;
    public string Message { get; init; } = "";
    /// <summary>Overrides the assembly version, as the preview's mock bridge does.</summary>
    public string? Version { get; init; }
    /// <summary>Signed out: the login screen covers the shell.</summary>
    public bool ShowLogin { get; init; }
}

public sealed partial class MainWindow : Window
{
    private readonly CoreClient core;
    private readonly TextBlock factSession = FactValue();
    private readonly TextBlock factDown = FactValue();
    private readonly TextBlock factUp = FactValue();
    private readonly TextBlock factVia = FactValue();

    public MainWindow(CoreClient core, MainViewState? preview)
    {
        this.core = core;
        InitializeComponent();
        ThemeManager.Register(Root);

        // useContentSize: the layout is built for a 640x440 client area.
        var scale = (double)DpiOf(this) / 96;
        AppWindow.ResizeClient(new SizeInt32((int)Math.Round(640 * scale), (int)Math.Round(440 * scale)));
        if (AppWindow.Presenter is OverlappedPresenter op)
        {
            op.IsResizable = false;
            op.IsMaximizable = false;
        }

        // The map is 336px with margin-left: -58px in a 268px grid column
        // (place-items: center). Its margin box (278px) overflows the column,
        // so Chromium starts it at the column's edge: 58px bled off the left.
        // Vertically it is centred in the stage. Under dir=rtl the column's
        // start edge is its right, and the physical left margin bleeds nothing.
        // .stage's min-height: the window less the shell's 14px padding and the header.
        ShellScroll.SizeChanged += (_, e) => Stage.MinHeight = Math.Max(0, e.NewSize.Height - 28 - 46);
        MapStage.SizeChanged += (_, e) =>
        {
            Canvas.SetLeft(Map, Strings.IsRtl ? 0 : -58);
            Canvas.SetTop(Map, (e.NewSize.Height - 336) / 2);
        };

        ApplyStaticText();
        BuildFacts();
        // The header menu opens Settings; so does the sign-in screen's gear.
        HeaderMenu.Attach(MenuBtn, Root);
        HeaderMenu.SettingsRequested += () => SettingsView.Open();
        if (Login.FindName("LoginSettingsBtn") is Button loginSettings)
        {
            loginSettings.Click += (_, _) =>
            {
                if (!SettingsView.Driven)
                {
                    SettingsView.Open();
                }
            };
        }
        ThemeManager.Changed += SyncBrand;
        SyncBrand();

        if (preview is not null)
        {
            Render(preview);
            Views.OverlayPreview.Apply(Root);
            return;
        }

        Render(new MainViewState());
        core.EventReceived += OnCoreEvent;
        core.StartEvents();
        _ = core.CallAsync("status.watch", new { intervalMs = 1000 });
    }

    private static uint DpiOf(Window w) => GetDpiForWindow(WinRT.Interop.WindowNative.GetWindowHandle(w));

    [System.Runtime.InteropServices.LibraryImport("user32.dll")]
    private static partial uint GetDpiForWindow(IntPtr hwnd);

    private void ApplyStaticText()
    {
        AppVersion.Text = "v" + (typeof(App).Assembly.GetName().Version?.ToString(3) ?? "-");
        HeroServerLabel.Text = Strings.Upper(Strings.T("hero.region"));
        ServerPickerLabel.Text = Strings.T("hero.allRegions");
        MultihopLabel.Text = Strings.T("multihop.title");
        HeroPqLabel.Text = Strings.T("hero.postQuantumBadge");
        ServerConnectBtn.Content = Strings.T("hero.connect");
        ServerDisconnectBtn.Content = Strings.T("hero.disconnect");
        ToolTipService.SetToolTip(ThemeToggleBtn, Strings.T("header.toggleTheme"));
        ToolTipService.SetToolTip(MenuBtn, Strings.T("header.menu"));
        ToolTipService.SetToolTip(MultihopBtn, Strings.T("multihop.hint"));
        ToolTipService.SetToolTip(ServerRotateBtn, Strings.T("hero.switchServer"));
        if (Strings.IsRtl)
        {
            Root.FlowDirection = FlowDirection.RightToLeft;
            // .hero-card's padding-right stays on the right.
            HeroCard.Padding = Controls.Ui.Phys(HeroCard.Padding);
            // .hero-dot's margin-left too: the dot starts at the right edge,
            // its glow ring centred on it, and the label 4px + the 7px gap on.
            HeroDot.Margin = new Thickness(0, 0, 8, 0);
            HeroDotGlow.Margin = new Thickness(-4, 0, 4, 0);
        }
        Controls.Ui.Untrack(StateText, HeroPqLabel, HeroHeadline, HeroServerLabel);
    }

    // .fact: padding-right 7px and a hairline after each but the last;
    // .fact + .fact adds padding-left 7px. Physical sides: dir=rtl keeps them.
    private void BuildFacts()
    {
        var facts = new[] { ("fact.session", factSession), ("fact.down", factDown), ("fact.up", factUp), ("fact.via", factVia) };
        for (var i = 0; i < facts.Length; i++)
        {
            var (key, value) = facts[i];
            var stack = new StackPanel();
            value.Tag = key switch { "fact.session" => "factSession", "fact.down" => "rxBytes", "fact.up" => "txBytes", _ => "factVia" };
            var keyText = new TextBlock
            {
                Tag = "fact-key",
                Text = Strings.Upper(Strings.T(key)),
                FontFamily = (FontFamily)Application.Current.Resources["BodyFont"],
                FontSize = 9.28,
                FontWeight = Microsoft.UI.Text.FontWeights.Bold,
                CharacterSpacing = 100,
                // CSS letter-spacing follows the last letter too: .1em of 9.28px.
                Margin = new Thickness(0, 0, 0.928, 0),
                Height = 12,
                LineHeight = 12,
                LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
            }.WithThemeForeground("TextSecondary");
            Controls.Ui.Untrack(keyText);
            stack.Children.Add(keyText);
            stack.Children.Add(value);
            var cell = new Border
            {
                Tag = "fact",
                Child = stack,
                Padding = Controls.Ui.Phys(i == 0 ? 0 : 7, 0, i == facts.Length - 1 ? 0 : 7, 0),
                BorderThickness = Controls.Ui.Phys(0, 0, i == facts.Length - 1 ? 0 : 1, 0),
            };
            cell.BorderBrush = new SolidColorBrush(ThemeManager.Token("BorderSubtle"));
            cell.ActualThemeChanged += (_, _) => cell.BorderBrush = new SolidColorBrush(ThemeManager.Token("BorderSubtle"));
            Facts.Children.Add(cell);
        }
    }

    private static TextBlock FactValue() => new TextBlock
    {
        // -.02em of letter-spacing after the last letter as well.
        Margin = new Thickness(0, 3, -0.256, 0),
        FontFamily = (FontFamily)Application.Current.Resources["MonoFont"],
        FontSize = 12.8,
        CharacterSpacing = -20,
        Height = 15,
        LineHeight = 15,
        LineStackingStrategy = LineStackingStrategy.BlockLineHeight,
        TextTrimming = TextTrimming.CharacterEllipsis,
        TextWrapping = TextWrapping.NoWrap,
    }.WithThemeForeground("TextPrimary");

    private void SyncBrand()
    {
        ThemeGlyph.Text = ThemeManager.IsLight ? "☽" : "☀";
        // Brand mark: the accent in dark, the grey Linux mark (#84847c) in light.
        BrandLogo.Foreground = ThemeManager.IsLight
            ? new SolidColorBrush(Windows.UI.Color.FromArgb(255, 0x84, 0x84, 0x7c))
            : (Brush)Application.Current.Resources["Accent"];
        // .panel: color-mix(surface 45%, transparent) over color-mix(border 30%, transparent).
        LogsSection.Background = new SolidColorBrush(ThemeManager.WithAlpha(ThemeManager.Token("BgSurface"), 0.45));
        LogsSection.BorderBrush = new SolidColorBrush(ThemeManager.WithAlpha(ThemeManager.Token("Border"), 0.30));
    }

    public void Render(MainViewState s)
    {
        if (s.Version is { } version)
        {
            AppVersion.Text = "v" + version;
        }
        Login.Visibility = s.ShowLogin ? Visibility.Visible : Visibility.Collapsed;
        var state = s.State;
        Map.SetState(state, s.Offline);

        StateText.Text = Strings.Upper(Strings.T("state." + state));
        var (dot, glow, kicker) = KickerColors(state, s.Offline);
        HeroDot.Fill = new SolidColorBrush(dot);
        HeroDotGlow.Fill = glow is { } g ? new SolidColorBrush(g) : new SolidColorBrush(Colors.Transparent);
        StateText.Foreground = new SolidColorBrush(kicker);

        HeroPq.Visibility = s.PostQuantum ? Visibility.Visible : Visibility.Collapsed;
        var success = ThemeManager.Token("SuccessColor");
        HeroPq.Background = new LinearGradientBrush
        {
            StartPoint = new Windows.Foundation.Point(0, 0),
            EndPoint = new Windows.Foundation.Point(1, 1),
            GradientStops =
            {
                new GradientStop { Color = ThemeManager.WithAlpha(success, 0.16), Offset = 0 },
                new GradientStop { Color = ThemeManager.WithAlpha(success, 0.04), Offset = 1 },
            },
        };
        HeroPq.BorderBrush = new SolidColorBrush(ThemeManager.WithAlpha(success, 0.38));
        HeroPqIcon.Foreground = new SolidColorBrush(success);
        HeroPqLabel.Foreground = new SolidColorBrush(success);

        // setHeadline: the catalogue's "{x}" is the emphasised word.
        var template = Strings.T("hero.headline." + state);
        var parts = template.Split("{x}");
        HeroHeadline.Inlines.Clear();
        HeroHeadline.Inlines.Add(new Microsoft.UI.Xaml.Documents.Run { Text = parts[0] });
        HeroHeadline.Inlines.Add(new Microsoft.UI.Xaml.Documents.Run
        {
            Text = Strings.T("hero.emphasis." + state),
            FontWeight = Microsoft.UI.Text.FontWeights.Bold,
        });
        if (parts.Length > 1)
        {
            HeroHeadline.Inlines.Add(new Microsoft.UI.Xaml.Documents.Run { Text = parts[1] });
        }
        HeroDetail.Text = s.Detail;

        factSession.Text = s.Session;
        factDown.Text = s.Down;
        factUp.Text = s.Up;
        factVia.Text = s.Via;
        Facts.InvalidateMeasure();

        // Patches arrive every second while connected (the session clock);
        // rebuild the tiles only when a region row actually changed.
        if (!s.Regions.SequenceEqual(renderedRegions))
        {
            renderedRegions = s.Regions;
            RenderRegions(s.Regions);
        }
        RegionMoreCount.Text = s.MoreCount;
        MultihopBtn.Visibility = s.MultihopVisible ? Visibility.Visible : Visibility.Collapsed;
        ServerRotateBtn.IsEnabled = s.CanRotate;
        MultihopBtn.IsChecked = s.MultihopOn;

        ServerConnectBtn.Visibility = s.ShowConnect ? Visibility.Visible : Visibility.Collapsed;
        ServerDisconnectBtn.Visibility = s.ShowConnect ? Visibility.Collapsed : Visibility.Visible;
        ServerConnectBtn.IsEnabled = s.ConnectEnabled;
        UiMessage.Text = s.Message;
    }

    private IReadOnlyList<RegionRow> renderedRegions = [];

    private void RenderRegions(IReadOnlyList<RegionRow> regions)
    {
        RegionSlots.Children.Clear();
        RegionSlots.RowDefinitions.Clear();
        for (var i = 0; i < regions.Count; i++)
        {
            if (i % 2 == 0)
            {
                RegionSlots.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            }
            var tile = new RegionTile(regions[i]);
            Grid.SetRow(tile, i / 2);
            Grid.SetColumn(tile, i % 2);
            RegionSlots.Children.Add(tile);
        }
    }

    // .hero-dot and .hero-kicker strong per .hero-card[data-state] and [data-offline].
    private static (Windows.UI.Color Dot, Windows.UI.Color? Glow, Windows.UI.Color Kicker) KickerColors(string state, bool offline)
    {
        var warning = ThemeManager.Token("WarningColor");
        if (offline)
        {
            return (warning, ThemeManager.Token("WarningGlow"), warning);
        }
        return state switch
        {
            "CONNECTED" => (ThemeManager.Token("SuccessColor"), ThemeManager.Token("SuccessGlow"), ThemeManager.Token("SuccessColor")),
            "CONNECTING" or "DISCONNECTING" => (warning, null, warning),
            "ERROR" => (ThemeManager.Token("DangerColor"), null, ThemeManager.Token("DangerColor")),
            "KILL_SWITCH" => (warning, ThemeManager.Token("WarningGlow"), warning),
            _ => (ThemeManager.Token("PillDotOff"), null, ThemeManager.Token("TextSecondary")),
        };
    }

    private void OnThemeToggle(object sender, RoutedEventArgs e) => ThemeManager.SetTheme(!ThemeManager.IsLight);

    // Raised on the core's event thread.
    private void OnCoreEvent(CoreEvent ev)
    {
        if (ev.Type != "status")
        {
            return;
        }
        var state = ev.Data.TryGetProperty("state", out var st) ? st.GetString() ?? "DISCONNECTED" : "DISCONNECTED";
        DispatcherQueue.TryEnqueue(() => Render(new MainViewState
        {
            State = state,
            ShowConnect = state is not ("CONNECTED" or "CONNECTING"),
        }));
    }

    private void OnConnectClick(object sender, RoutedEventArgs e)
    {
        // Connecting is the presenter's provisionAndConnect flow (docs/native-desktop.md).
    }

    private void OnDisconnectClick(object sender, RoutedEventArgs e)
    {
    }
}
