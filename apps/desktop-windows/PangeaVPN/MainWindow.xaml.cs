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
    /// <summary>#state: t(state).</summary>
    public string StateLabel { get; init; } = "";
    /// <summary>#heroHeadline's children, setHeadline's text and strong.</summary>
    public IReadOnlyList<(string Text, bool Strong)> Headline { get; init; } = [];
    /// <summary>.fact-key in order: Session, Down, Up, Via.</summary>
    public IReadOnlyList<string> FactKeys { get; init; } = [];
    public string PqLabel { get; init; } = "";
    public string PqTitle { get; init; } = "";
    /// <summary>#heroSplit's label and title.</summary>
    public string SplitLabel { get; init; } = "";
    public string SplitTitle { get; init; } = "";
    /// <summary>#heroInspect's label and title (syncInspectedNotice).</summary>
    public string InspectLabel { get; init; } = "";
    public string InspectTitle { get; init; } = "";
    /// <summary>#heroTailscaleDns's label and title.</summary>
    public string TailscaleDnsLabel { get; init; } = "";
    public string TailscaleDnsTitle { get; init; } = "";
    public string ServerLabel { get; init; } = "";
    public string PickerLabel { get; init; } = "";
    public string MultihopLabel { get; init; } = "";
    public string ConnectLabel { get; init; } = "";
    public string DisconnectLabel { get; init; } = "";
    /// <summary>title attributes: the tooltips.</summary>
    public string ThemeTitle { get; init; } = "";
    public string MenuTitle { get; init; } = "";
    public string MultihopTitle { get; init; } = "";
    public string RotateTitle { get; init; } = "";
    public bool PostQuantum { get; init; }
    public bool Split { get; init; }
    public bool Inspected { get; init; }
    public bool TailscaleDns { get; init; }
    public string Detail { get; init; } = "";
    public string Session { get; init; } = "—";
    public string Down { get; init; } = "—";
    public string Up { get; init; } = "—";
    public string Via { get; init; } = "—";
    public IReadOnlyList<RegionRow> Regions { get; init; } = [];
    /// <summary>.region-slots.is-multihop: Entry → Exit.</summary>
    public bool MultihopSlots { get; init; }
    public string MoreCount { get; init; } = "";

    /// <summary>html[data-region-style]: how the hero's regions are drawn.</summary>
    public RegionLayout RegionLayout { get; init; }

    /// <summary>--region-current-label: the drawer card's caption ("Your location").</summary>
    public string CurrentLabel { get; init; } = "";
    public bool MultihopVisible { get; init; } = true;
    public bool MultihopOn { get; init; }
    /// <summary>canRotate(): another server in the region to switch to, while connected.</summary>
    public bool CanRotate { get; init; }
    public bool ShowConnect { get; init; } = true;
    public bool ConnectEnabled { get; init; } = true;
    public string Message { get; init; } = "";
    /// <summary>#appVersion.</summary>
    public string Version { get; init; } = "";
    /// <summary>Signed out: the login screen covers the shell.</summary>
    public bool ShowLogin { get; init; }
}

public sealed partial class MainWindow : Window
{
    private readonly TextBlock[] factKeys = new TextBlock[4];
    private readonly TextBlock factSession = FactValue();
    private readonly TextBlock factDown = FactValue();
    private readonly TextBlock factUp = FactValue();
    private readonly TextBlock factVia = FactValue();

    public MainWindow()
    {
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

        ApplyDirection();
        BuildFacts();
        HeaderMenu.Attach(MenuBtn, Root);
        ThemeManager.Changed += SyncBrand;
        SyncBrand();
    }

    private static uint DpiOf(Window w) => GetDpiForWindow(WinRT.Interop.WindowNative.GetWindowHandle(w));

    [System.Runtime.InteropServices.LibraryImport("user32.dll")]
    private static partial uint GetDpiForWindow(IntPtr hwnd);

    // html[dir=rtl]: the layout mirrors, but physical CSS sides stay put.
    private void ApplyDirection()
    {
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
        Controls.Ui.Untrack(StateText, HeroPqLabel, HeroSplitLabel, HeroInspectLabel, HeroTailscaleDnsLabel, HeroHeadline, HeroServerLabel);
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
            var keyText = factKeys[i] = new TextBlock
            {
                Tag = "fact-key",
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
        AppVersion.Text = s.Version;
        Login.Visibility = s.ShowLogin ? Visibility.Visible : Visibility.Collapsed;
        var state = s.State;
        Map.SetState(state, s.Offline);

        // .hero-kicker strong: text-transform: uppercase.
        StateText.Text = Strings.Upper(s.StateLabel);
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
        // .hero-pq-label, .hero-server-label and .fact-key: text-transform: uppercase.
        HeroPqLabel.Text = Strings.Upper(s.PqLabel);

        // .hero-split: the accent on --accent-glow, color-mix(accent 38%) around.
        HeroSplit.Visibility = s.Split ? Visibility.Visible : Visibility.Collapsed;
        var accent = (Brush)Application.Current.Resources["Accent"];
        HeroSplit.Background = (Brush)Application.Current.Resources["AccentGlow"];
        HeroSplit.BorderBrush = new SolidColorBrush(ThemeManager.WithAlpha(ThemeManager.AccentColor, 0.38));
        HeroSplitIcon.Foreground = accent;
        HeroSplitLabel.Foreground = accent;
        HeroSplitLabel.Text = s.SplitLabel;

        // .hero-inspect: --warning on color-mix(warning 14%), color-mix(warning 38%) around.
        HeroInspect.Visibility = s.Inspected ? Visibility.Visible : Visibility.Collapsed;
        var warning = ThemeManager.Token("WarningColor");
        HeroInspect.Background = new SolidColorBrush(ThemeManager.WithAlpha(warning, 0.14));
        HeroInspect.BorderBrush = new SolidColorBrush(ThemeManager.WithAlpha(warning, 0.38));
        HeroInspectIcon.Foreground = new SolidColorBrush(warning);
        HeroInspectLabel.Foreground = new SolidColorBrush(warning);
        HeroInspectLabel.Text = s.InspectLabel;

        // .hero-dns: --text-secondary, mixed the same way.
        HeroTailscaleDns.Visibility = s.TailscaleDns ? Visibility.Visible : Visibility.Collapsed;
        var grey = ThemeManager.Token("TextSecondary");
        HeroTailscaleDns.Background = new SolidColorBrush(ThemeManager.WithAlpha(grey, 0.14));
        HeroTailscaleDns.BorderBrush = new SolidColorBrush(ThemeManager.WithAlpha(grey, 0.38));
        HeroTailscaleDnsIcon.Foreground = new SolidColorBrush(grey);
        HeroTailscaleDnsLabel.Foreground = new SolidColorBrush(grey);
        HeroTailscaleDnsLabel.Text = s.TailscaleDnsLabel;

        if (!s.Headline.SequenceEqual(renderedHeadline))
        {
            renderedHeadline = s.Headline;
            HeroHeadline.Inlines.Clear();
            foreach (var (text, strong) in s.Headline)
            {
                var run = new Microsoft.UI.Xaml.Documents.Run { Text = text };
                if (strong)
                {
                    run.FontWeight = Microsoft.UI.Text.FontWeights.Bold;
                }
                HeroHeadline.Inlines.Add(run);
            }
        }
        HeroDetail.Text = s.Detail;
        AriaView.Written(HeroDetail);

        for (var i = 0; i < factKeys.Length && i < s.FactKeys.Count; i++)
        {
            factKeys[i].Text = Strings.Upper(s.FactKeys[i]);
        }
        factSession.Text = s.Session;
        factDown.Text = s.Down;
        factUp.Text = s.Up;
        factVia.Text = s.Via;
        Facts.InvalidateMeasure();

        // Patches arrive every second while connected (the session clock);
        // rebuild the tiles only when a region row actually changed.
        if (s.RegionLayout != renderedLayout)
        {
            renderedLayout = s.RegionLayout;
            RestyleRegions(s.RegionLayout);
            renderedRegions = [];
        }
        if (!s.Regions.SequenceEqual(renderedRegions) || s.MultihopSlots != renderedMultihop || s.CurrentLabel != RegionRowView.CurrentLabel)
        {
            renderedRegions = s.Regions;
            renderedMultihop = s.MultihopSlots;
            RegionRowView.CurrentLabel = s.CurrentLabel;
            RenderRegions(s.Regions, s.MultihopSlots, s.RegionLayout);
        }
        HeroServerLabel.Text = Strings.Upper(s.ServerLabel);
        MoreText(s.RegionLayout, s.PickerLabel, s.MoreCount);
        MultihopLabel.Text = s.MultihopLabel;
        MultihopBtn.Visibility = s.MultihopVisible ? Visibility.Visible : Visibility.Collapsed;
        ServerRotateBtn.IsEnabled = s.CanRotate;
        MultihopBtn.IsChecked = s.MultihopOn;

        ServerConnectBtn.Visibility = s.ShowConnect ? Visibility.Visible : Visibility.Collapsed;
        ServerDisconnectBtn.Visibility = s.ShowConnect ? Visibility.Collapsed : Visibility.Visible;
        ServerConnectBtn.IsEnabled = s.ConnectEnabled;
        ServerConnectBtn.Content = s.ConnectLabel;
        ServerDisconnectBtn.Content = s.DisconnectLabel;
        UiMessage.Text = s.Message;

        TitleTip(ThemeToggleBtn, s.ThemeTitle);
        TitleTip(MenuBtn, s.MenuTitle);
        TitleTip(MultihopBtn, s.MultihopTitle);
        TitleTip(ServerRotateBtn, s.RotateTitle);
        TitleTip(HeroPq, s.PqTitle);
        TitleTip(HeroSplit, s.SplitTitle);
        TitleTip(HeroInspect, s.InspectTitle);
        TitleTip(HeroTailscaleDns, s.TailscaleDnsTitle);
    }

    // The title attribute: a tooltip, set only when it changes.
    private static void TitleTip(DependencyObject el, string title)
    {
        if (ToolTipService.GetToolTip(el) as string != title)
        {
            ToolTipService.SetToolTip(el, title.Length > 0 ? title : null);
        }
    }

    private IReadOnlyList<(string, bool)> renderedHeadline = [];
    private IReadOnlyList<RegionRow> renderedRegions = [];
    private bool renderedMultihop;
    private RegionLayout? renderedLayout;

    private void RenderRegions(IReadOnlyList<RegionRow> regions, bool multihop, RegionLayout layout)
    {
        RegionSlots.Children.Clear();
        RegionSlots.RowDefinitions.Clear();
        if (layout != RegionLayout.Tiles)
        {
            RegionSlots.ColumnSpacing = 0;
            var slots = RegionRowsPanel(regions, multihop, layout);
            Grid.SetColumnSpan(slots, 2);
            RegionSlots.Children.Add(slots);
            return;
        }
        // Tiles: .region-slots.is-multihop { column-gap: 22px } with an accent
        // arrow (::after, 1rem) centred between the hops; dir=rtl points it left.
        RegionSlots.ColumnSpacing = multihop ? 22 : 8;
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
        if (multihop && RegionSlots.RowDefinitions.Count > 0)
        {
            // Centred on the whole box, across the gap; drawn over the tiles.
            var arrow = new TextBlock
            {
                Text = Strings.IsRtl ? "←" : "→",
                FontFamily = (FontFamily)Application.Current.Resources["BodyFont"],
                FontSize = 16,
                HorizontalAlignment = HorizontalAlignment.Center,
                VerticalAlignment = VerticalAlignment.Center,
                IsHitTestVisible = false,
                Foreground = (Brush)Application.Current.Resources["Accent"],
            };
            Grid.SetColumnSpan(arrow, 2);
            Grid.SetRowSpan(arrow, RegionSlots.RowDefinitions.Count);
            RegionSlots.Children.Add(arrow);
        }
    }

    // The stylesheet's .hero-dot and .hero-kicker strong colours per
    // .hero-card[data-state] and body[data-offline]: CSS, not a rule of the app's.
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
}
