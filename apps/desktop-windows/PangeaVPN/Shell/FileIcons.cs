using System.Runtime.InteropServices;
using System.Runtime.InteropServices.WindowsRuntime;
using Windows.Graphics.Imaging;
using Windows.Storage.Streams;

namespace PangeaVPN.Shell;

/// <summary>
/// app.getFileIcon(path, { size }) as a PNG data URL: the shell's icon for
/// the file, 16px for "small" and 32px for "normal" and "large", as
/// Electron gives on Windows.
/// </summary>
internal static class FileIcons
{
    [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
    private struct SHFILEINFO
    {
        public IntPtr hIcon;
        public int iIcon;
        public uint dwAttributes;
        [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 260)] public string szDisplayName;
        [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 80)] public string szTypeName;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct ICONINFO
    {
        public bool fIcon;
        public int xHotspot, yHotspot;
        public IntPtr hbmMask, hbmColor;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct BITMAPINFOHEADER
    {
        public int biSize, biWidth, biHeight;
        public short biPlanes, biBitCount;
        public int biCompression, biSizeImage, biXPelsPerMeter, biYPelsPerMeter, biClrUsed, biClrImportant;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct BITMAP
    {
        public int bmType, bmWidth, bmHeight, bmWidthBytes;
        public short bmPlanes, bmBitsPixel;
        public IntPtr bmBits;
    }

    [DllImport("shell32.dll", CharSet = CharSet.Unicode)]
    private static extern IntPtr SHGetFileInfo(string path, uint attrs, ref SHFILEINFO info, int size, uint flags);
    [DllImport("user32.dll")] private static extern bool GetIconInfo(IntPtr icon, out ICONINFO info);
    [DllImport("user32.dll")] private static extern bool DestroyIcon(IntPtr icon);
    [DllImport("gdi32.dll")] private static extern bool DeleteObject(IntPtr obj);
    [DllImport("gdi32.dll")] private static extern int GetObject(IntPtr obj, int size, out BITMAP bmp);
    [DllImport("user32.dll")] private static extern IntPtr GetDC(IntPtr hwnd);
    [DllImport("user32.dll")] private static extern int ReleaseDC(IntPtr hwnd, IntPtr dc);
    [DllImport("gdi32.dll")]
    private static extern int GetDIBits(IntPtr dc, IntPtr bmp, uint start, uint lines, byte[] bits, ref BITMAPINFOHEADER info, uint usage);

    private const uint SHGFI_ICON = 0x100, SHGFI_LARGEICON = 0x0, SHGFI_SMALLICON = 0x1;

    public static async Task<string> DataUrl(string path, string size)
    {
        var info = new SHFILEINFO();
        var flags = SHGFI_ICON | (size == "small" ? SHGFI_SMALLICON : SHGFI_LARGEICON);
        if (SHGetFileInfo(path, 0, ref info, Marshal.SizeOf<SHFILEINFO>(), flags) == IntPtr.Zero || info.hIcon == IntPtr.Zero)
        {
            throw new FileNotFoundException("no icon", path);
        }
        try
        {
            var (w, h, bgra) = Pixels(info.hIcon);
            using var stream = new InMemoryRandomAccessStream();
            var encoder = await BitmapEncoder.CreateAsync(BitmapEncoder.PngEncoderId, stream);
            encoder.SetPixelData(BitmapPixelFormat.Bgra8, BitmapAlphaMode.Straight, (uint)w, (uint)h, 96, 96, bgra);
            await encoder.FlushAsync();
            var bytes = new byte[stream.Size];
            await stream.GetInputStreamAt(0).ReadAsync(bytes.AsBuffer(), (uint)bytes.Length, InputStreamOptions.None);
            return "data:image/png;base64," + Convert.ToBase64String(bytes);
        }
        finally
        {
            DestroyIcon(info.hIcon);
        }
    }

    private static (int W, int H, byte[] Bgra) Pixels(IntPtr icon)
    {
        GetIconInfo(icon, out var ii);
        try
        {
            GetObject(ii.hbmColor, Marshal.SizeOf<BITMAP>(), out var bmp);
            int w = bmp.bmWidth, h = bmp.bmHeight;
            var header = new BITMAPINFOHEADER
            {
                biSize = Marshal.SizeOf<BITMAPINFOHEADER>(),
                biWidth = w,
                biHeight = -h,
                biPlanes = 1,
                biBitCount = 32,
            };
            var bits = new byte[w * h * 4];
            var dc = GetDC(IntPtr.Zero);
            GetDIBits(dc, ii.hbmColor, 0, (uint)h, bits, ref header, 0);
            // Icons without an alpha channel carry their shape in the mask.
            var hasAlpha = false;
            for (var i = 3; i < bits.Length; i += 4)
            {
                if (bits[i] != 0)
                {
                    hasAlpha = true;
                    break;
                }
            }
            if (!hasAlpha && ii.hbmMask != IntPtr.Zero)
            {
                var mask = new byte[w * h * 4];
                var mh = header with { biHeight = -h };
                GetDIBits(dc, ii.hbmMask, 0, (uint)h, mask, ref mh, 0);
                for (var i = 0; i < bits.Length; i += 4)
                {
                    bits[i + 3] = mask[i] == 0 ? (byte)255 : (byte)0;
                }
            }
            ReleaseDC(IntPtr.Zero, dc);
            return (w, h, bits);
        }
        finally
        {
            DeleteObject(ii.hbmColor);
            DeleteObject(ii.hbmMask);
        }
    }
}
