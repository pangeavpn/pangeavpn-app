using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using PangeaVPN.Controls;
using PangeaVPN.Core;
using PangeaVPN.Views;

namespace PangeaVPN.Shell;

/// <summary>
/// The overlays over the main screen, each opened, closed and filled from
/// its element as index.ts leaves it; what the user does in them goes back
/// as the DOM event the renderer would have had.
/// </summary>
internal sealed partial class PresenterShell
{
    private ServerPickerView? picker;
    private MultihopPopoverView? entryPop;
    private FrameworkElement? heroCard;
    private Panel? regionSlots;
    private bool? pickerShown;
    private bool? entryPopShown;
    private UpdateModalView? updateView;
    private DiagnosticsModalView? diagnosticsView;
    private DevicesModalView? devicesView;
    private bool? updateShown;
    private bool? diagnosticsShown;
    private bool? devicesShown;
    private ToastHost? toasts;
    private LoadingView? loading;
    private DaemonRecoveryView? recovery;
    private string? loadingState;
    private bool? recoveryShown;
    private bool? recoveryWorking;
    private DeviceLimitView? deviceLimit;
    private FrameworkElement? logsSection;
    private ExpiredView? expired;

    private void BindOverlays(FrameworkElement root)
    {
        picker = root.FindName("ServerPicker") as ServerPickerView;
        entryPop = root.FindName("MultihopPopover") as MultihopPopoverView;
        heroCard = root.FindName("HeroCard") as FrameworkElement;
        regionSlots = root.FindName("RegionSlots") as Panel;
        if (picker is not null)
        {
            picker.Driven = true;
            picker.RegionActivated += (row, node) => ClickKey("serverPickerOverlayList", node?.DomKey ?? row.DomKey);
            picker.ExpandRequested += region => ClickKey("serverPickerOverlayList", region.ExpandKey);
        }
        // A click on a modal's backdrop is a click on its .update-overlay, which closes it.
        updateView = root.FindName("UpdateView") as UpdateModalView;
        diagnosticsView = root.FindName("DiagnosticsView") as DiagnosticsModalView;
        devicesView = root.FindName("DevicesView") as DevicesModalView;
        if (updateView is not null)
        {
            updateView.Driven = true;
            updateView.BackdropClicked += () => session.Click("updateOverlay");
        }
        if (diagnosticsView is not null)
        {
            diagnosticsView.Driven = true;
            diagnosticsView.BackdropClicked += () => session.Click("diagnosticsModal");
        }
        if (devicesView is not null)
        {
            devicesView.Driven = true;
            devicesView.BackdropClicked += () => session.Click("devicesModal");
        }
        deviceLimit = root.FindName("DeviceLimitView") as DeviceLimitView;
        logsSection = root.FindName("LogsSection") as FrameworkElement;
        if (root.FindName("LogsToggle") is Button logsToggle)
        {
            logsToggle.Click += (_, _) =>
            {
                if (session.Document["logsSection"]?.FindClass("collapse-toggle") is { } toggle)
                {
                    session.Click(toggle);
                }
            };
        }
        expired = root.FindName("ExpiredView") as ExpiredView;
        loading = root.FindName("LoadingView") as LoadingView;
        recovery = root.FindName("DaemonRecoveryView") as DaemonRecoveryView;
        toasts = root.FindName("ToastContainer") as ToastHost;
        if (toasts is not null)
        {
            toasts.Driven = true;
            toasts.Placed += (nid, box) => session.Geometry(new Dictionary<long, UiGeometry>
            {
                [nid] = new(box.Top, box.Bottom, box.Left, box.Right),
            });
            toasts.PointerMovedOver += at => session.PointerMove(at.X, at.Y);
        }
        if (entryPop is not null)
        {
            entryPop.Driven = true;
            entryPop.ChipClicked += chip => ClickKey("multihopEntryChips", chip.DomKey);
            // index.ts closes it on a pointerdown anywhere but the popover and the entry tile.
            entryPop.OutsidePressed += () =>
            {
                if (session.Document.Body is { } body)
                {
                    session.PointerDown(body, 0, 0);
                }
            };
        }
    }

    private void SyncOverlays(UiDocument d)
    {
        SyncPicker(d);
        SyncEntryPop(d);
        SyncModals(d);
        if (toasts is not null && d["toastContainer"] is { } container)
        {
            toasts.Sync(container);
        }
        SyncBoot(d);
        SyncScreens(d);
        SyncLogs(d);
    }

    // #logsSection[hidden] below the stage, .is-open showing its content, and #logs's text.
    private void SyncLogs(UiDocument d)
    {
        if (logsSection is null || window?.Content is not FrameworkElement root || d["logsSection"] is not { } section)
        {
            return;
        }
        logsSection.Visibility = section.Hidden ? Visibility.Collapsed : Visibility.Visible;
        if (section.Hidden)
        {
            return;
        }
        var open = section.Has("is-open");
        if (root.FindName("LogsSectionContent") is FrameworkElement content)
        {
            content.Visibility = open ? Visibility.Visible : Visibility.Collapsed;
        }
        if (root.FindName("LogsArrowTurn") is Microsoft.UI.Xaml.Media.RotateTransform turn)
        {
            turn.Angle = open ? 180 : 0;
        }
        if (root.FindName("LogsTitle") is TextBlock title && section.FindClass("collapse-toggle")?.Elements.FirstOrDefault() is { } label)
        {
            title.Text = label.TextContent;
        }
        if (root.FindName("LogsText") is TextBlock text && d["logs"] is { } logs && text.Text != logs.TextContent)
        {
            text.Text = logs.TextContent;
        }
        Mirror(root, d, "copyDiagnosticsBtn", "copyLogsBtn", "openLogsFolderBtn", "sendDiagnosticsBtn", "clearLogsBtn");
    }

    // The screens that cover the window or the stage: #deviceLimitScreen[hidden], #expiredScreen[hidden].
    private void SyncScreens(UiDocument d)
    {
        if (expired is not null && d["expiredScreen"] is { } screen)
        {
            expired.Visibility = screen.Hidden ? Visibility.Collapsed : Visibility.Visible;
            if (!screen.Hidden)
            {
                expired.Render(screen, d);
            }
        }
        if (deviceLimit is not null && d["deviceLimitScreen"] is { } limit)
        {
            deviceLimit.Visibility = limit.Hidden ? Visibility.Collapsed : Visibility.Visible;
            if (!limit.Hidden)
            {
                deviceLimit.Render(limit, ui);
                Mirror(deviceLimit, d, "deviceLimitTitle", "deviceLimitSubtitle", "deviceLimitContinueBtn",
                    "deviceLimitLogoutBtn", "deviceLimitMessage");
            }
        }
    }

    // #loadingScreen until display: none (animateOut fades it first), and #daemonRecoveryScreen[hidden].
    private void SyncBoot(UiDocument d)
    {
        if (loading is not null && d["loadingScreen"] is { } screen)
        {
            Mirror(loading, d, "loadingMessage");
            var state = screen.Css("display") == "none" ? "gone" : screen.Css("opacity") == "0" ? "leaving" : "shown";
            if (state != loadingState)
            {
                var was = loadingState;
                loadingState = state;
                switch (state)
                {
                    case "shown":
                        loading.Show(d["loadingMessage"]?.TextContent ?? "");
                        break;
                    case "leaving":
                        loading.Hide();
                        break;
                    case "gone" when was != "leaving":
                        loading.Visibility = Visibility.Collapsed;
                        break;
                }
            }
        }
        if (recovery is not null && d["daemonRecoveryScreen"] is { } rec)
        {
            var working = rec.Attr("data-state") == "working";
            if (working != (recoveryWorking ?? false))
            {
                recoveryWorking = working;
                recovery.SetWorking(working);
            }
            Mirror(recovery, d, "daemonRecoveryTitle", "daemonRecoveryDescription", "daemonRecoveryBtn", "daemonRecoveryMessage");
            if (d["daemonRecoveryBtn"]?.FindClass("daemon-recovery-button-label") is { } label)
            {
                recovery.SetButtonLabel(label.TextContent);
            }
            Toggle(!rec.Hidden, ref recoveryShown, () => recovery.Visibility = Visibility.Visible, () =>
            {
                recovery.Hide();
                recoveryWorking = null;
            });
        }
    }

    /// <summary>Shows or hides a view as its element's state flips, once per flip.</summary>
    private static void Toggle(bool open, ref bool? shown, Action show, Action hide)
    {
        if (open == (shown ?? false))
        {
            return;
        }
        shown = open;
        if (open)
        {
            show();
        }
        else
        {
            hide();
        }
    }

    // The .update-overlay modals: #updateOverlay, #diagnosticsModal, #devicesModal.
    private void SyncModals(UiDocument d)
    {
        if (updateView is not null && d["updateOverlay"] is { } update)
        {
            Mirror(updateView, d, "updateCurrentVersion", "updateLatestVersion", "updateDownloadBtn", "updateMessage");
            Toggle(update.Has("visible"), ref updateShown, updateView.Open, updateView.Hide);
        }
        if (diagnosticsView is not null && d["diagnosticsModal"] is { } diagnostics)
        {
            Mirror(diagnosticsView, d, "diagnosticsConfirm", "diagnosticsCancelBtn", "diagnosticsSendBtn", "diagnosticsResult",
                "diagnosticsResultTitle", "diagnosticsCode", "diagnosticsResultBody", "diagnosticsCopyCodeBtn", "diagnosticsDoneBtn");
            // The code's box is the native element; #diagnosticsCode is its text.
            if (diagnosticsView.FindName("DiagnosticsCodeBox") is FrameworkElement codeBox)
            {
                codeBox.Visibility = d["diagnosticsCode"] is { Hidden: false } ? Visibility.Visible : Visibility.Collapsed;
            }
            Toggle(diagnostics.Has("visible"), ref diagnosticsShown, diagnosticsView.Open, diagnosticsView.Hide);
        }
        if (devicesView is not null && d["devicesModal"] is { } devices)
        {
            if (d["devicesModalList"] is { } list)
            {
                devicesView.Render(list, ui);
            }
            Mirror(devicesView, d, "devicesModalMessage");
            Toggle(devices.Has("visible"), ref devicesShown, devicesView.Open, devicesView.Hide);
        }
    }

    /// <summary>Clicks the element with this key under the element with this id.</summary>
    private void ClickKey(string scopeId, string? key)
    {
        if (key is not null && session.Document[scopeId] is { } scope && scope.Find(n => n.Key == key) is { } node)
        {
            session.Click(node);
        }
    }

    // #serverPickerOverlay.visible and its list.
    private void SyncPicker(UiDocument d)
    {
        if (picker is null || d["serverPickerOverlay"] is not { } overlay)
        {
            return;
        }
        picker.Render(PickerFromDom.Build(d));
        var open = overlay.Has("visible");
        if (open == (pickerShown ?? false))
        {
            return;
        }
        pickerShown = open;
        if (open)
        {
            picker.Open();
        }
        else
        {
            picker.Close();
        }
    }

    // #multihopEntryPop[hidden], its chips and hint, under the entry tile.
    private void SyncEntryPop(UiDocument d)
    {
        if (entryPop is null || d["multihopEntryPop"] is not { } pop)
        {
            return;
        }
        var chips = d["multihopEntryChips"]?.Elements.Where(n => n.Has("multihop-chip")).Select(c =>
        {
            var auto = c.FindClass("multihop-chip-auto") is not null;
            return new EntryChip(
                c.Key,
                auto ? null : "",
                c.FindClass("multihop-chip-name")?.TextContent ?? "",
                c.Attr("aria-checked") == "true",
                c.Disabled,
                c.Attr("title"))
            {
                FlagSvg = c.FindClass("multihop-chip-flag")?.SvgMarkup,
                DomKey = c.Key,
            };
        }).ToList() ?? [];
        var hint = d["multihopEntryHint"];
        entryPop.Render(chips, hint is null || hint.Hidden ? "" : hint.TextContent);
        var open = !pop.Hidden;
        if (open == (entryPopShown ?? false))
        {
            return;
        }
        entryPopShown = open;
        if (!open)
        {
            entryPop.Close();
            return;
        }
        // Placed from the shell's own layout: index.ts read the same boxes.
        var rows = d["regionSlots"]?.Elements.Where(n => n.Has("region-row")).ToList() ?? [];
        var slot = rows.FindIndex(n => n.Has("region-entry-slot"));
        var tiles = regionSlots?.Children.OfType<RegionTile>().ToList() ?? [];
        FrameworkElement? anchor = slot >= 0 && slot < tiles.Count ? tiles[slot] : regionSlots;
        if (heroCard is not null && anchor is not null)
        {
            entryPop.Open(heroCard, anchor);
        }
    }
}
