using System.Runtime.InteropServices.WindowsRuntime;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Imaging;
using Microsoft.UI.Xaml.Shapes;

namespace PangeaVPN.Controls;

/// <summary>
/// .update-overlay.visible's backdrop: rgba(0,0,0,0.55) over the page behind,
/// blurred by backdrop-filter: blur(6px). XAML has no backdrop filter, so on
/// Capture() this renders the window's root grid, with its host and whatever
/// lies above hidden, into a bitmap and blurs it the way Skia does, a
/// Gaussian of sigma 6px approximated by three box passes.
/// </summary>
public sealed class ModalBackdrop : Grid
{
    public const double Sigma = 6;

    private readonly Image snapshot = new() { Stretch = Stretch.Fill, IsHitTestVisible = false };

    public ModalBackdrop()
    {
        // The page behind, blurred: a backdrop, not an image to read.
        Microsoft.UI.Xaml.Automation.AutomationProperties.SetAccessibilityView(snapshot, Microsoft.UI.Xaml.Automation.Peers.AccessibilityView.Raw);
        Children.Add(snapshot);
        Children.Add(new Rectangle { Fill = new SolidColorBrush(Windows.UI.Color.FromArgb(140, 0, 0, 0)) });
        // A click on the backdrop itself (not the card) dismisses, as the overlay's click handler does.
        Background = new SolidColorBrush(Microsoft.UI.Colors.Transparent);
    }

    /// <summary>Renders and blurs what lies behind the modal that hosts this backdrop.</summary>
    public async Task CaptureAsync(FrameworkElement host)
    {
        snapshot.Source = null;
        if (host.Parent is not Panel root || root.ActualWidth <= 0 || XamlRoot is null)
        {
            return;
        }
        var scale = XamlRoot.RasterizationScale;
        var pw = (int)Math.Round(root.ActualWidth * scale);
        var ph = (int)Math.Round(root.ActualHeight * scale);
        var buffer = new float[pw * ph * 4];
        // The whole root as it stands, with the host and everything above it
        // hidden. RenderTargetBitmap covers all an element draws, overflow
        // included (the map bleeds off the window's edge), which would move
        // its origin; clipping each child to its own box keeps it the window's.
        var restore = new List<Action>();
        var above = false;
        foreach (var child in root.Children)
        {
            above |= child == host;
            if (child is not FrameworkElement fe || fe.Visibility != Visibility.Visible)
            {
                continue;
            }
            if (above)
            {
                var opacity = fe.Opacity;
                fe.Opacity = 0;
                restore.Add(() => fe.Opacity = opacity);
            }
            if (fe.Clip is null)
            {
                fe.Clip = new RectangleGeometry { Rect = new Windows.Foundation.Rect(0, 0, fe.ActualWidth, fe.ActualHeight) };
                restore.Add(() => fe.Clip = null);
            }
        }
        var rtb = new RenderTargetBitmap();
        try
        {
            await rtb.RenderAsync(root);
        }
        finally
        {
            restore.ForEach(r => r());
        }
        var pixels = (await rtb.GetPixelsAsync()).ToArray();
        Over(buffer, pw, ph, pixels, rtb.PixelWidth, rtb.PixelHeight, 0, 0);
        var sigma = Sigma * scale;
        Blur(buffer, pw, ph, sigma);
        var bmp = new WriteableBitmap(pw, ph);
        var bytes = new byte[pw * ph * 4];
        for (var i = 0; i < bytes.Length; i++)
        {
            bytes[i] = (byte)Math.Clamp(Math.Round(buffer[i]), 0, 255);
        }
        using (var s = bmp.PixelBuffer.AsStream())
        {
            s.Write(bytes, 0, bytes.Length);
        }
        bmp.Invalidate();
        snapshot.Source = bmp;
        // The snapshot is in screen orientation; under RTL the backdrop would mirror it back.
        snapshot.FlowDirection = FlowDirection.LeftToRight;
    }

    // Premultiplied BGRA source-over at an offset.
    internal static void Over(float[] dst, int dw, int dh, byte[] src, int sw, int sh, int ox, int oy)
    {
        for (var y = 0; y < sh; y++)
        {
            var dy = y + oy;
            if (dy < 0 || dy >= dh)
            {
                continue;
            }
            for (var x = 0; x < sw; x++)
            {
                var dx = x + ox;
                if (dx < 0 || dx >= dw)
                {
                    continue;
                }
                var si = (y * sw + x) * 4;
                var sa = src[si + 3];
                if (sa == 0)
                {
                    continue;
                }
                var di = (dy * dw + dx) * 4;
                var k = 1 - sa / 255f;
                dst[di] = src[si] + dst[di] * k;
                dst[di + 1] = src[si + 1] + dst[di + 1] * k;
                dst[di + 2] = src[si + 2] + dst[di + 2] * k;
                dst[di + 3] = sa + dst[di + 3] * k;
            }
        }
    }

    /// <summary>Three box blurs whose combined variance is sigma² (Kovesi's "boxes for Gauss"), edges clamped.</summary>
    internal static void Blur(float[] buf, int w, int h, double sigma)
    {
        const int n = 3;
        var wIdeal = Math.Sqrt(12 * sigma * sigma / n + 1);
        var wl = (int)Math.Floor(wIdeal);
        if (wl % 2 == 0)
        {
            wl--;
        }
        var wu = wl + 2;
        var m = (int)Math.Round((12 * sigma * sigma - (double)n * wl * wl - 4.0 * n * wl - 3.0 * n) / (-4.0 * wl - 4));
        var tmp = new float[buf.Length];
        for (var i = 0; i < n; i++)
        {
            var r = ((i < m ? wl : wu) - 1) / 2;
            BoxH(buf, tmp, w, h, r);
            BoxV(tmp, buf, w, h, r);
        }
    }

    private static void BoxH(float[] src, float[] dst, int w, int h, int r)
    {
        var inv = 1f / (2f * r + 1f);
        for (var y = 0; y < h; y++)
        {
            var row = y * w;
            for (var c = 0; c < 4; c++)
            {
                float acc = 0;
                for (var k = -r; k <= r; k++)
                {
                    acc += src[(row + Math.Clamp(k, 0, w - 1)) * 4 + c];
                }
                for (var x = 0; x < w; x++)
                {
                    dst[(row + x) * 4 + c] = acc * inv;
                    acc += src[(row + Math.Min(x + r + 1, w - 1)) * 4 + c] - src[(row + Math.Max(x - r, 0)) * 4 + c];
                }
            }
        }
    }

    private static void BoxV(float[] src, float[] dst, int w, int h, int r)
    {
        var inv = 1f / (2f * r + 1f);
        for (var x = 0; x < w; x++)
        {
            for (var c = 0; c < 4; c++)
            {
                float acc = 0;
                for (var k = -r; k <= r; k++)
                {
                    acc += src[(Math.Clamp(k, 0, h - 1) * w + x) * 4 + c];
                }
                for (var y = 0; y < h; y++)
                {
                    dst[(y * w + x) * 4 + c] = acc * inv;
                    acc += src[(Math.Min(y + r + 1, h - 1) * w + x) * 4 + c] - src[(Math.Max(y - r, 0) * w + x) * 4 + c];
                }
            }
        }
    }
}
