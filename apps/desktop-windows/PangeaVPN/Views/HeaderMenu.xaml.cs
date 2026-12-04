using System.Runtime.InteropServices.WindowsRuntime;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Input;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Animation;
using Microsoft.UI.Xaml.Media.Imaging;
using PangeaVPN.Controls;
using PangeaVPN.Theme;

namespace PangeaVPN.Views;

/// <summary>
/// The header's menu (#menuDropdown): Settings, and Update Available when an
/// update waits. It fades in and drops 8px over 150ms; a click anywhere
/// outside it or the menu button closes it.
/// </summary>
public sealed partial class HeaderMenu : UserControl
{
    private Button? menuButton;
    private FrameworkElement? backdropSource;
    private Storyboard? motion;
    private bool open;

    public HeaderMenu()
    {
        InitializeComponent();
        MenuSettingsBtn.Click += (_, _) =>
        {
            if (Driven)
            {
                return;
            }
            Close();
            SettingsRequested?.Invoke();
        };
        MenuUpdateBtn.Click += (_, _) =>
        {
            if (Driven)
            {
                return;
            }
            Close();
            UpdateRequested?.Invoke();
        };
        ThemeManager.Changed += Paint;
        ActualThemeChanged += (_, _) => Paint();
        Paint();
    }

    /// <summary>menuSettingsBtn: the menu closes and Settings opens.</summary>
    public event Action? SettingsRequested;

    /// <summary>menuUpdateBtn.</summary>
    public event Action? UpdateRequested;

    public bool IsOpen => open;

    /// <summary>Run by the presenter: #menuDropdown.open decides, and an outside press is reported.</summary>
    public bool Driven { get; set; }

    /// <summary>Driven: a press outside the menu, for the document's click handler.</summary>
    public event Action? OutsidePressed;

    /// <summary>Whether #menuUpdateBtn shows (an update is available).</summary>
    public bool UpdateAvailable
    {
        get => MenuUpdateBtn.Visibility == Visibility.Visible;
        set => MenuUpdateBtn.Visibility = value ? Visibility.Visible : Visibility.Collapsed;
    }

    /// <summary>
    /// Hooks the header's menu button, and the element whose pixels make the
    /// backdrop (the window's root, painted before the menu shows).
    /// </summary>
    public void Attach(Button menuBtn, FrameworkElement backdrop)
    {
        menuButton = menuBtn;
        backdropSource = backdrop;
        menuBtn.Click += (_, _) =>
        {
            if (!Driven)
            {
                Toggle();
            }
        };
        // document click: a press outside the menu and its button closes it.
        backdrop.AddHandler(PointerPressedEvent, new PointerEventHandler((_, e) =>
        {
            if (open && e.OriginalSource is DependencyObject d
                && !ToggleRow.IsInside(d, MenuDropdown) && !ToggleRow.IsInside(d, menuBtn))
            {
                if (Driven)
                {
                    OutsidePressed?.Invoke();
                }
                else
                {
                    Close();
                }
            }
        }), true);
        if (Preview.Current?.Query.GetValueOrDefault("open") == "menu")
        {
            // After the shell has laid out and painted, as the oracle clicks after load.
            var timer = DispatcherQueue.CreateTimer();
            timer.Interval = TimeSpan.FromMilliseconds(600);
            timer.IsRepeating = false;
            timer.Tick += (_, _) => _ = OpenAsync();
            previewTimer = timer;
            timer.Start();
        }
    }

    // Held: a collected DispatcherQueueTimer never fires.
    private Microsoft.UI.Dispatching.DispatcherQueueTimer? previewTimer;

    public void Toggle()
    {
        if (open)
        {
            Close();
        }
        else
        {
            _ = OpenAsync();
        }
    }

    public async Task OpenAsync()
    {
        if (open)
        {
            return;
        }
        open = true;
        await CaptureBackdropAsync();
        MenuDropdown.Visibility = Visibility.Visible;
        Animate(true);
    }

    public void Close()
    {
        if (!open)
        {
            return;
        }
        open = false;
        Animate(false);
    }

    // .menu-dropdown → .open: opacity 0 → 1 and translateY(-8px) → 0, 150ms ease.
    private void Animate(bool show)
    {
        motion?.Stop();
        var (fromY, toY) = show ? (-8.0, 0.0) : (Drop.Y, -8.0);
        var (fromO, toO) = show ? (0.0, 1.0) : (MenuDropdown.Opacity, 0.0);
        motion = Motion.Curve(Drop, "Y", fromY, toY, 150, Motion.Ease);
        var fade = Motion.Curve(MenuDropdown, "Opacity", fromO, toO, 150, Motion.Ease);
        foreach (var child in fade.Children.ToList())
        {
            fade.Children.Remove(child);
            motion.Children.Add(child);
        }
        motion.Completed += (_, _) =>
        {
            Drop.Y = toY;
            MenuDropdown.Opacity = toO;
            if (!show)
            {
                MenuDropdown.Visibility = Visibility.Collapsed;
            }
        };
        motion.Begin();
    }

    /// <summary>The theme's colour-mixes and card shadow.</summary>
    private void Paint()
    {
        var light = ThemeManager.IsLight;
        Surface.Background = new SolidColorBrush(ThemeManager.WithAlpha(ThemeManager.Token("BgSurface"), 0.5));
        Surface.BorderBrush = new SolidColorBrush(ThemeManager.WithAlpha(ThemeManager.Token("Border"), 0.3));
        ShadowNear.ShadowOpacity = light ? 0.04 : 0.12;
        ShadowFar.ShadowOpacity = light ? 0.06 : 0.24;
    }

    /// <summary>
    /// backdrop-filter: blur(4px): renders what is under the menu, then a
    /// Gaussian blur with sigma 4px (CSS blur takes the standard deviation),
    /// mirrored at the edges as Chromium's backdrop filter samples.
    /// </summary>
    private async Task CaptureBackdropAsync()
    {
        if (backdropSource is null || XamlRoot is null)
        {
            return;
        }
        try
        {
            var rtb = new RenderTargetBitmap();
            await rtb.RenderAsync(backdropSource);
            var pixels = (await rtb.GetPixelsAsync()).ToArray();
            int pw = rtb.PixelWidth, ph = rtb.PixelHeight;
            if (pw == 0 || ph == 0)
            {
                return;
            }
            var scale = pw / backdropSource.ActualWidth;
            // The menu's box in the source's pixels. The two corners, as the
            // flow may mirror the transform.
            MenuDropdown.Visibility = Visibility.Visible;
            MenuDropdown.Opacity = 0;
            Drop.Y = 0;
            UpdateLayout();
            var t = MenuDropdown.TransformToVisual(backdropSource);
            var a = t.TransformPoint(default);
            var b = t.TransformPoint(new Windows.Foundation.Point(MenuDropdown.ActualWidth, MenuDropdown.ActualHeight));
            var x0 = (int)Math.Round(Math.Min(a.X, b.X) * scale);
            var y0 = (int)Math.Round(Math.Min(a.Y, b.Y) * scale);
            var w = (int)Math.Round(MenuDropdown.ActualWidth * scale);
            var h = (int)Math.Round(MenuDropdown.ActualHeight * scale);
            if (w <= 0 || h <= 0)
            {
                return;
            }
            var crop = new float[w * h * 4];
            for (var y = 0; y < h; y++)
            {
                var sy = Math.Clamp(y0 + y, 0, ph - 1);
                for (var x = 0; x < w; x++)
                {
                    var sx = Math.Clamp(x0 + x, 0, pw - 1);
                    var si = (sy * pw + sx) * 4;
                    var di = (y * w + x) * 4;
                    crop[di] = pixels[si];
                    crop[di + 1] = pixels[si + 1];
                    crop[di + 2] = pixels[si + 2];
                    crop[di + 3] = pixels[si + 3];
                }
            }
            var blurred = Blur(crop, w, h, 4 * scale);
            var bmp = new WriteableBitmap(w, h);
            var data = new byte[w * h * 4];
            for (var i = 0; i < data.Length; i++)
            {
                data[i] = (byte)Math.Clamp(Math.Round(blurred[i]), 0, 255);
            }
            using (var s = bmp.PixelBuffer.AsStream())
            {
                s.Write(data, 0, data.Length);
            }
            bmp.Invalidate();
            Backdrop.Background = new ImageBrush { ImageSource = bmp, Stretch = Stretch.Fill };
        }
        catch (Exception ex)
        {
            UiLog.Write($"menu: backdrop capture failed {ex.Message}");
        }
    }

    /// <summary>A separable Gaussian over premultiplied BGRA, mirrored at the edges.</summary>
    private static float[] Blur(float[] src, int w, int h, double sigma)
    {
        var radius = (int)Math.Ceiling(sigma * 3);
        var kernel = new float[radius * 2 + 1];
        double sum = 0;
        for (var i = -radius; i <= radius; i++)
        {
            sum += kernel[i + radius] = (float)Math.Exp(-(i * i) / (2 * sigma * sigma));
        }
        for (var i = 0; i < kernel.Length; i++)
        {
            kernel[i] /= (float)sum;
        }
        static int Mirror(int i, int n)
        {
            if (n == 1)
            {
                return 0;
            }
            var period = 2 * n - 2;
            i = ((i % period) + period) % period;
            return i < n ? i : period - i;
        }
        var tmp = new float[src.Length];
        var dst = new float[src.Length];
        for (var y = 0; y < h; y++)
        {
            for (var x = 0; x < w; x++)
            {
                float b = 0, g = 0, r = 0, a = 0;
                for (var k = -radius; k <= radius; k++)
                {
                    var si = (y * w + Mirror(x + k, w)) * 4;
                    var kw = kernel[k + radius];
                    b += src[si] * kw;
                    g += src[si + 1] * kw;
                    r += src[si + 2] * kw;
                    a += src[si + 3] * kw;
                }
                var di = (y * w + x) * 4;
                tmp[di] = b;
                tmp[di + 1] = g;
                tmp[di + 2] = r;
                tmp[di + 3] = a;
            }
        }
        for (var y = 0; y < h; y++)
        {
            for (var x = 0; x < w; x++)
            {
                float b = 0, g = 0, r = 0, a = 0;
                for (var k = -radius; k <= radius; k++)
                {
                    var si = (Mirror(y + k, h) * w + x) * 4;
                    var kw = kernel[k + radius];
                    b += tmp[si] * kw;
                    g += tmp[si + 1] * kw;
                    r += tmp[si + 2] * kw;
                    a += tmp[si + 3] * kw;
                }
                var di = (y * w + x) * 4;
                dst[di] = b;
                dst[di + 1] = g;
                dst[di + 2] = r;
                dst[di + 3] = a;
            }
        }
        return dst;
    }
}
