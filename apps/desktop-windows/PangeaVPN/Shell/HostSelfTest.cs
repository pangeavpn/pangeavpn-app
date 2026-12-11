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
            var results = new List<object>();
            HostService? host = null;
            // Whatever goes wrong, the file is written and the app exits: a
            // caller waits on both.
            try
            {
            host = new HostService(core, window);
            var icon = Path.Combine(AppContext.BaseDirectory, "build", "PangeaVPN.ico");
            var lnk = FirstStartMenuLink();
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
            }
            catch (Exception ex)
            {
                results.Add(new { method = "selftest", ok = false, error = ex.Message });
            }
            finally
            {
                try
                {
                    host?.Dispose();
                }
                catch (Exception ex)
                {
                    results.Add(new { method = "dispose", ok = false, error = ex.Message });
                }
                try
                {
                    File.WriteAllText(file, JsonSerializer.Serialize(results, new JsonSerializerOptions { WriteIndented = true }));
                }
                catch (Exception ex)
                {
                    UiLog.Write($"host-selftest: could not write {file}: {ex.Message}");
                }
                Application.Current.Exit();
            }
        };
        timer.Start();
    }

    /// <summary>Any shortcut from the all-users Start Menu, "" when there is
    /// none or a folder under it cannot be read.</summary>
    private static string FirstStartMenuLink()
    {
        try
        {
            var options = new EnumerationOptions { RecurseSubdirectories = true, IgnoreInaccessible = true };
            return Directory.EnumerateFiles(Environment.GetFolderPath(Environment.SpecialFolder.CommonStartMenu), "*.lnk", options).FirstOrDefault() ?? "";
        }
        catch (Exception)
        {
            return "";
        }
    }
}
