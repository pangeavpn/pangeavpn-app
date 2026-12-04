using System.Text.Json;
using Microsoft.UI.Xaml;
using PangeaVPN.Core;

namespace PangeaVPN.Shell;

/// <summary>
/// --host-selftest=&lt;file&gt;: runs each host call the shell implements once,
/// against this machine, writes what came back, and exits. It shows no
/// notification (only asks whether they are supported) and removes the
/// tray icon and hotkey it adds.
/// </summary>
internal static class HostSelfTest
{
    private static Microsoft.UI.Dispatching.DispatcherQueueTimer? timer;

    public static void Schedule(Window window, CoreClient core, string[] args)
    {
        var arg = args.FirstOrDefault(a => a.StartsWith("--host-selftest=", StringComparison.Ordinal));
        if (arg is null)
        {
            return;
        }
        var file = arg["--host-selftest=".Length..];
        timer = window.DispatcherQueue.CreateTimer();
        timer.Interval = TimeSpan.FromMilliseconds(1500);
        timer.IsRepeating = false;
        timer.Tick += async (_, _) =>
        {
            var host = new HostService(core, window);
            var results = new List<object>();
            var icon = Path.Combine(AppContext.BaseDirectory, "build", "PangeaVPN.ico");
            var lnk = Directory.EnumerateFiles(Environment.GetFolderPath(Environment.SpecialFolder.CommonStartMenu), "*.lnk", SearchOption.AllDirectories).FirstOrDefault() ?? "";
            var steps = new (string Method, string Args)[]
            {
                ("createWindow", """[{"width":640,"height":440,"center":true,"frame":true,"useContentSize":true,"resizable":false}]"""),
                ("windowState", "[]"),
                ("windowPosition", "[]"),
                ("setWindowOpacity", "[0.5]"),
                ("setWindowOpacity", "[1]"),
                ("cursorScreenPoint", "[]"),
                ("primaryDisplay", "[]"),
                ("allDisplays", "[]"),
                ("createTray", JsonSerializer.Serialize(new[] { icon, "PangeaVPN" })),
                ("setTrayToolTip", """["PangeaVPN (Disconnected)"]"""),
                ("setTrayMenu", """[[{"id":"status","label":"Status","enabled":false},{"separator":true},{"id":"quit","label":"Quit","enabled":true}]]"""),
                ("trayBounds", "[]"),
                ("registerShortcut", """["CommandOrControl+Alt+Shift+F12"]"""),
                ("isShortcutRegistered", """["CommandOrControl+Alt+Shift+F12"]"""),
                ("registerShortcut", """["CommandOrControl+Alt+Shift+F12"]"""),
                ("unregisterShortcut", """["CommandOrControl+Alt+Shift+F12"]"""),
                ("isShortcutRegistered", """["CommandOrControl+Alt+Shift+F12"]"""),
                ("notificationsSupported", "[]"),
                ("fileIcon", JsonSerializer.Serialize(new[] { Environment.ProcessPath!, "normal" })),
                ("readShortcutLink", JsonSerializer.Serialize(new[] { lnk })),
                ("locale", "[]"),
                ("installSecurityGuards", "[]"),
                ("destroyTray", "[]"),
            };
            foreach (var (method, json) in steps)
            {
                try
                {
                    var r = await host.RunForTest(method, json);
                    if (r is string s && s.StartsWith("data:", StringComparison.Ordinal))
                    {
                        r = s[..40] + $"… ({s.Length} chars)";
                    }
                    results.Add(new { method, ok = true, result = r });
                }
                catch (Exception ex)
                {
                    results.Add(new { method, ok = false, error = ex.Message });
                }
            }
            host.Dispose();
            File.WriteAllText(file, JsonSerializer.Serialize(results, new JsonSerializerOptions { WriteIndented = true }));
            Application.Current.Exit();
        };
        timer.Start();
    }
}
