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
