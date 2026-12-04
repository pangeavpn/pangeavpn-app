namespace PangeaVPN.Shell;

/// <summary>
/// Electron accelerator strings ("CommandOrControl+Alt+Shift+F12") as
/// RegisterHotKey modifiers and a virtual-key code, with Electron's names.
/// </summary>
public static class Accelerator
{
    private static readonly Dictionary<string, uint> Keys = Build();

    private static Dictionary<string, uint> Build()
    {
        var k = new Dictionary<string, uint>(StringComparer.OrdinalIgnoreCase);
        for (var c = 'A'; c <= 'Z'; c++)
        {
            k[c.ToString()] = c;
        }
        for (var c = '0'; c <= '9'; c++)
        {
            k[c.ToString()] = c;
            k["num" + c] = (uint)(0x60 + (c - '0'));
        }
        for (var f = 1; f <= 24; f++)
        {
            k["F" + f] = (uint)(0x6F + f);
        }
        void Add(uint vk, params string[] names)
        {
            foreach (var n in names)
            {
                k[n] = vk;
            }
        }
        Add(0x08, "Backspace");
        Add(0x09, "Tab");
        Add(0x0D, "Return", "Enter");
        Add(0x13, "Pause");
        Add(0x14, "Capslock");
        Add(0x1B, "Escape", "Esc");
        Add(0x20, "Space");
        Add(0x21, "PageUp");
        Add(0x22, "PageDown");
        Add(0x23, "End");
        Add(0x24, "Home");
        Add(0x25, "Left");
        Add(0x26, "Up");
        Add(0x27, "Right");
        Add(0x28, "Down");
        Add(0x2C, "PrintScreen");
        Add(0x2D, "Insert");
        Add(0x2E, "Delete");
        Add(0x90, "Numlock");
        Add(0x91, "Scrolllock");
        Add(0x6A, "nummult");
        Add(0x6B, "numadd");
        Add(0x6D, "numsub");
        Add(0x6E, "numdec");
        Add(0x6F, "numdiv");
        Add(0xAD, "VolumeMute");
        Add(0xAE, "VolumeDown");
        Add(0xAF, "VolumeUp");
        Add(0xB0, "MediaNextTrack");
        Add(0xB1, "MediaPreviousTrack");
        Add(0xB2, "MediaStop");
        Add(0xB3, "MediaPlayPause");
        Add(0xBA, ";");
        Add(0xBB, "=", "Plus");
        Add(0xBC, ",");
        Add(0xBD, "-");
        Add(0xBE, ".");
        Add(0xBF, "/");
        Add(0xC0, "`");
        Add(0xDB, "[");
        Add(0xDC, "\\");
        Add(0xDD, "]");
        Add(0xDE, "'");
        return k;
    }

    public static bool TryParse(string accelerator, out uint modifiers, out uint vk)
    {
        modifiers = 0;
        vk = 0;
        var parts = accelerator.Split('+');
        // "Plus" is the key; a trailing "+" (as in "Ctrl++") is too.
        for (var i = 0; i < parts.Length; i++)
        {
            var part = parts[i].Trim();
            if (part.Length == 0 && i == parts.Length - 1 && i > 0)
            {
                part = "Plus";
            }
            switch (part.ToLowerInvariant())
            {
                case "commandorcontrol":
                case "cmdorctrl":
                case "control":
                case "ctrl":
                    modifiers |= Win32.MOD_CONTROL;
                    continue;
                case "alt":
                case "option":
                case "altgr":
                    modifiers |= Win32.MOD_ALT;
                    continue;
                case "shift":
                    modifiers |= Win32.MOD_SHIFT;
                    continue;
                case "super":
                case "meta":
                case "command":
                case "cmd":
                    modifiers |= Win32.MOD_WIN;
                    continue;
            }
            if (vk != 0 || !Keys.TryGetValue(part, out vk))
            {
                vk = 0;
                return false;
            }
        }
        return vk != 0;
    }
}
