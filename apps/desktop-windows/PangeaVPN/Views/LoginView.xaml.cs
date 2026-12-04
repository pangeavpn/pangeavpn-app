using System.Numerics;
using Microsoft.UI.Composition;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Hosting;
using Microsoft.UI.Xaml.Media;
using PangeaVPN.Controls;
using PangeaVPN.Core;
using PangeaVPN.Theme;
using Px = PangeaVPN.Controls.PaintLayer.Px;

namespace PangeaVPN.Views;

/// <summary>The sign-in screen (#loginScreen), drawn with styles.css's numbers.</summary>
public sealed partial class LoginView : UserControl
{
    private DropShadow? mapGlow;

    public LoginView()
    {
        InitializeComponent();
        ApplyText();
        LoginScreenMessage.MinBlockHeight(20);
        // h1 asks for weight 650. CSS font matching picks the nearest heavier
        // face Chromium sees, Bold, rather than a variable-font instance.
        LoginWordmarkTitle.FontWeight = Microsoft.UI.Text.FontWeights.Bold;

        AsideBackground.Paint = PaintAside;
        AsideOverlay.Paint = PaintAsideOverlay;

        // .login-map: 300px square, centred at 50%, then translate(-50%, -60%).
        LoginAside.SizeChanged += (_, e) =>
        {
            Canvas.SetLeft(LoginMapHost, e.NewSize.Width / 2 - 150);
            Canvas.SetTop(LoginMapHost, e.NewSize.Height / 2 - 180);
        };
        Loaded += (_, _) => AttachMapGlow();
        ThemeManager.Changed += Sync;
        Sync();
    }

    private void ApplyText()
    {
        LoginWordmarkTitle.Text = Strings.T("app.brand");
        BrowserSignInBtn.Content = Strings.T("login.browser.signIn");
        LoginNote.Text = Strings.T("login.browser.note");
        LoginOrText.Text = Strings.Upper(Strings.T("login.or"));
        LoginSubtitleText.Text = Strings.T("login.subtitle");
        LoginDashboardLinkText.Text = Strings.T("login.getToken");
        LoginTokenInput.PlaceholderText = Strings.T("login.tokenPlaceholder");
        Microsoft.UI.Xaml.Automation.AutomationProperties.SetName(LoginTokenInput, Strings.T("login.tokenAriaLabel"));
        LoginScreenBtn.Content = Strings.T("login.signIn");
        BrowserSignInPairLabel.Text = Strings.T("login.browser.pairLabel");
        BrowserSignInCodeInput.PlaceholderText = Strings.T("login.browser.codePlaceholder");
        Microsoft.UI.Xaml.Automation.AutomationProperties.SetName(BrowserSignInCodeInput, Strings.T("login.browser.codeAriaLabel"));
        ToolTipService.SetToolTip(LoginThemeToggleBtn, Strings.T("header.toggleTheme"));
        ToolTipService.SetToolTip(LoginSettingsBtn, Strings.T("settings.title"));
    }

    private void Sync()
    {
        LoginThemeGlyph.Text = ThemeManager.IsLight ? "☽" : "☀";
        BrowserSignInPairDash.Stroke = new SolidColorBrush(ThemeManager.WithAlpha(ThemeManager.AccentColor, 0.6));
        if (mapGlow is not null)
        {
            // drop-shadow(0 0 18px accent/0.35) in dark; filter: none in light.
            mapGlow.Color = ThemeManager.AccentColor;
            mapGlow.Opacity = ThemeManager.IsLight ? 0 : 0.35f;
        }
    }

    private void OnThemeToggle(object sender, RoutedEventArgs e) => ThemeManager.SetTheme(!ThemeManager.IsLight);

    /// <summary>
    /// filter: drop-shadow on the map: a blurred, accent-tinted copy of the
    /// map's own strokes behind it.
    /// </summary>
    private void AttachMapGlow()
    {
        if (mapGlow is not null)
        {
            return;
        }
        var mapVisual = ElementCompositionPreview.GetElementVisual(LoginMap);
        var compositor = mapVisual.Compositor;
        var surface = compositor.CreateVisualSurface();
        surface.SourceVisual = mapVisual;
        surface.SourceSize = new Vector2(300, 300);
        mapGlow = compositor.CreateDropShadow();
        mapGlow.Mask = compositor.CreateSurfaceBrush(surface);
        // CSS blurs with sigma = radius / 2; the compositor's radius is about 3 sigma.
        mapGlow.BlurRadius = 27;
        mapGlow.Offset = Vector3.Zero;
        var sprite = compositor.CreateSpriteVisual();
        sprite.Size = new Vector2(300, 300);
        sprite.Shadow = mapGlow;
        ElementCompositionPreview.SetElementChildVisual(LoginMapGlow, sprite);
        Sync();
    }

    /// <summary>
    /// .login-aside's background layers, top first:
    ///   radial-gradient(circle at 42% 46%, accent/0.22, transparent 62%)
    ///   radial-gradient(circle, accent/0.16 1px, transparent 1.4px) 0 0 / 16px 16px
    ///   var(--bg-base)
    /// </summary>
    private static Func<double, double, Px> PaintAside(double w, double h)
    {
        var accent = ThemeManager.AccentColor;
        var bg = Px.Of(ThemeManager.Token("BgBase"));
        // The glow: a circle sized to the farthest corner, fading out by 62%.
        double cx = 0.42 * w, cy = 0.46 * h;
        var far = Math.Sqrt(Math.Pow(Math.Max(cx, w - cx), 2) + Math.Pow(Math.Max(cy, h - cy), 2));
        return (x, y) =>
        {
            // The dot grid: each 16px tile has a dot at its centre (8, 8).
            var dx = x % 16 - 8;
            var dy = y % 16 - 8;
            var r = Math.Sqrt(dx * dx + dy * dy);
            var dot = r <= 1 ? 1 : r >= 1.4 ? 0 : (1.4 - r) / 0.4;
            var c = Px.Of(accent, 0.16 * dot).Over(bg);
            var t = Math.Sqrt((x - cx) * (x - cx) + (y - cy) * (y - cy)) / (0.62 * far);
            return Px.Of(accent, 0.22 * Math.Max(0, 1 - t)).Over(c);
        };
    }

    /// <summary>
    /// Over the map: .login-aside::after (linear-gradient(to top, bg-base 4%,
    /// transparent 42%)), then the sign-in column's box-shadow
    /// (-24px 0 48px rgba(0,0,0,.18); light: -12px 0 32px rgba(30,28,28,.05)).
    /// </summary>
    private static Func<double, double, Px> PaintAsideOverlay(double w, double h)
    {
        var bg = ThemeManager.Token("BgBase");
        var light = ThemeManager.IsLight;
        double offset = light ? -12 : -24, blur = light ? 32 : 48, alpha = light ? 0.05 : 0.18;
        var shadowColor = light ? Windows.UI.Color.FromArgb(255, 30, 28, 28) : Windows.UI.Color.FromArgb(255, 0, 0, 0);
        return (x, y) =>
        {
            var fromBottom = (h - y) / h;
            var fade = fromBottom <= 0.04 ? 1 : fromBottom >= 0.42 ? 0 : 1 - (fromBottom - 0.04) / 0.38;
            // The column starts where the aside ends and is 352px wide.
            var cover = PaintLayer.ShadowCoverage(x, y, w + offset, 0, w + 352 + offset, h, blur);
            return Px.Of(shadowColor, alpha * cover).Over(Px.Of(bg, fade));
        };
    }
}
