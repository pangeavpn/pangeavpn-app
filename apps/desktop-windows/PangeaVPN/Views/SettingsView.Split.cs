using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using PangeaVPN.Controls;
using PangeaVPN.Core;
using PangeaVPN.Theme;

namespace PangeaVPN.Views;

/// <summary>
/// A row of the excluded-apps list seen for the first time: its element,
/// its path's, and the path's room (clientWidth) against the whole path's
/// width (scrollWidth), in CSS pixels.
/// </summary>
public sealed record SplitRowSeen(long Row, long Path, double ClientWidth, double ScrollWidth);

/// <summary>
/// Split tunnelling as split.go leaves it in the tree, beyond what
/// <see cref="SettingsViewState"/> carries: the notes under the section's
/// fields and atop the picker, whether "Find another app…" can be used, and
/// #splitTunnelList's group titles, empty lines and app rows. The
/// presenter's IntersectionObservers are told what comes into view: the
/// section (it starts the app scan early) and each row (it fetches the
/// row's icon and trims its path).
/// </summary>
public sealed partial class SettingsView
{
    // The list observer's rootMargin, "48px 0px".
    private const double SplitRootMargin = 48;

    private readonly Dictionary<long, SplitAppRow> splitRows = [];
    private readonly HashSet<long> splitSeen = [];
    private string? splitListShape;
    private bool splitCheckQueued;
    private bool splitSectionInView;

    /// <summary>Rows of the excluded-apps list came into view, each once.</summary>
    public event Action<IReadOnlyList<SplitRowSeen>>? SplitRowsSeen;

    /// <summary>The split tunnelling section scrolled into the open pane.</summary>
    public event Action? SplitSectionSeen;

    private void WireSplit()
    {
        SplitTunnelScroller.ViewChanged += (_, _) => QueueSplitCheck();
        SplitTunnelScroller.SizeChanged += (_, _) => QueueSplitCheck();
        SettingsPane.ViewChanged += (_, _) => CheckSplitSection();
        SettingsPane.SizeChanged += (_, _) => CheckSplitSection();
    }

    /// <summary>The notes, the browse button and the list, from the tree.</summary>
    public void RenderSplitTree(UiDocument d, UiActions ui)
    {
        // .settings-field-hint.split-note: muted, or by data-tone.
        Note(SplitTunnelAppsNote, d["splitTunnelAppsNote"], "TextMuted");
        Note(SplitTunnelCidrsError, d["splitTunnelCidrsError"], "TextMuted");
        Note(SplitTunnelCidrsDropped, d["splitTunnelCidrsDropped"], "TextMuted");
        SplitTunnelPending.Visibility = d["splitTunnelPending"] is { Hidden: false } ? Visibility.Visible : Visibility.Collapsed;
        // .settings-field-input[aria-invalid="true"] { border-color: var(--danger) }: ranges the service turned down.
        var invalid = d["splitTunnelCidrsInput"]?.Attr("aria-invalid") == "true";
        if (invalid != !ReferenceEquals(SplitTunnelCidrsInput.ReadLocalValue(Control.BorderBrushProperty), DependencyProperty.UnsetValue))
        {
            if (invalid)
            {
                SplitTunnelCidrsInput.BorderBrush = new SolidColorBrush(ThemeManager.Token("Danger"));
            }
            else
            {
                SplitTunnelCidrsInput.ClearValue(Control.BorderBrushProperty);
            }
        }

        // .split-pane-note: the picker's standing note (switched off, or apps
        // that cannot be excluded here), with Turn on when it is off.
        SplitTunnelPaneNote.Visibility = d["splitTunnelPaneNote"] is { Hidden: false } ? Visibility.Visible : Visibility.Collapsed;
        Note(SplitTunnelPaneNoteText, d["splitTunnelPaneNoteText"], "TextPrimary");
        SplitTunnelTurnOnBtn.Visibility = d["splitTunnelTurnOnBtn"] is { Hidden: false } ? Visibility.Visible : Visibility.Collapsed;
        // Disabled until the service answers, and where it cannot exclude apps at all.
        if (d["splitTunnelBrowseBtn"] is { } browse)
        {
            SplitTunnelBrowseBtn.IsEnabled = !browse.Disabled;
        }
        if (d["splitTunnelList"] is { } list)
        {
            RenderSplitList(list, ui);
        }
    }

    // setSplitNote: the text, shown when there is some, in its tone's colour.
    private static void Note(TextBlock block, UiNode? node, string token)
    {
        var text = node is null || node.Hidden ? "" : node.TextContent;
        if (block.Text != text)
        {
            block.Text = text;
        }
        block.Visibility = text.Length > 0 ? Visibility.Visible : Visibility.Collapsed;
        var color = ThemeManager.Token(node?.Attr("data-tone") switch
        {
            "warn" => "Warning",
            "error" => "Danger",
            _ => token,
        });
        if (block.Foreground is not SolidColorBrush brush || brush.Color != color)
        {
            block.Foreground = new SolidColorBrush(color);
        }
    }

    /// <summary>
    /// drawSplitList's children in its order. A row stays the same control
    /// for as long as the presenter keeps its element (a visit to the
    /// picker), updated in place; the list is laid out again only when its
    /// shape changes (a search, a browsed app, the scan coming in), not on
    /// a switch's flip.
    /// </summary>
    private void RenderSplitList(UiNode list, UiActions ui)
    {
        var elements = list.Elements.ToList();
        var live = elements.Where(e => e.Has("split-app-row")).Select(e => e.Nid).ToHashSet();
        foreach (var gone in splitRows.Keys.Where(nid => !live.Contains(nid)).ToList())
        {
            splitRows.Remove(gone);
            splitSeen.Remove(gone);
        }
        foreach (var el in elements.Where(e => e.Has("split-app-row")))
        {
            if (splitRows.TryGetValue(el.Nid, out var row))
            {
                row.Update(el);
            }
            else
            {
                row = new SplitAppRow(el, ui);
                // Laid out (the pane opened, a row came in): look again for rows in view.
                row.SizeChanged += (_, _) => QueueSplitCheck();
                splitRows[el.Nid] = row;
            }
        }
        var shape = string.Join('\u0001', elements.Select(e => e.Has("split-app-row")
            ? "row:" + e.Nid
            : $"{e.Tag}:{(e.FindClass("spinner") is null ? "" : "spin:")}{e.TextContent}"));
        if (shape == splitListShape)
        {
            return;
        }
        splitListShape = shape;
        SplitTunnelList.Children.Clear();
        foreach (var el in elements)
        {
            if (el.Has("split-app-row"))
            {
                SplitTunnelList.Children.Add(splitRows[el.Nid]);
            }
            else if (el.Has("split-group-title"))
            {
                SplitTunnelList.Children.Add(SplitGroupTitle(el.TextContent));
            }
            else if (el.Has("split-empty"))
            {
                SplitTunnelList.Children.Add(SplitEmptyLine(el.TextContent, el.FindClass("spinner") is not null));
            }
        }
        QueueSplitCheck();
    }

    /// <summary>.split-group-title: margin 6px 2px 0, 0.68rem/600, 0.06em, uppercase, muted.</summary>
    private static TextBlock SplitGroupTitle(string text)
    {
        var title = Controls.Ui.Text(Strings.Upper(text), 10.88, 15, "TextMuted", weight: Microsoft.UI.Text.FontWeights.SemiBold,
            tag: "split-group-title").Tracked(0.06);
        title.Margin = new Thickness(2 + title.Margin.Left, 6, 2 + title.Margin.Right, 0);
        title.TextTrimming = TextTrimming.CharacterEllipsis;
        return title;
    }

    /// <summary>.split-empty: a 14px spinner while it works, 8px, then the line; margin 0 2px 2px, 0.78rem at 1.4, muted.</summary>
    private static Grid SplitEmptyLine(string text, bool working)
    {
        var line = new Grid { Tag = "split-empty", Margin = new Thickness(2, 0, 2, 2), ColumnSpacing = working ? 8 : 0 };
        line.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        line.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        if (working)
        {
            line.Children.Add(new Spinner { VerticalAlignment = VerticalAlignment.Center });
        }
        var words = Controls.Ui.Text(text.Trim(), 12.48, 17.47, "TextMuted");
        words.TextWrapping = TextWrapping.Wrap;
        words.VerticalAlignment = VerticalAlignment.Center;
        Grid.SetColumn(words, 1);
        line.Children.Add(words);
        return line;
    }

    private void QueueSplitCheck()
    {
        if (splitCheckQueued)
        {
            return;
        }
        splitCheckQueued = true;
        // After layout: a row's place is known once it has been arranged.
        DispatcherQueue.TryEnqueue(Microsoft.UI.Dispatching.DispatcherQueuePriority.Low, () =>
        {
            splitCheckQueued = false;
            CheckSplitRows();
        });
    }

    // The rows within 48px of the list's view that were not reported yet.
    private void CheckSplitRows()
    {
        if (!IsOpen || activeSubpane != SplitTunnelPane || SplitTunnelScroller.ViewportHeight <= 0)
        {
            return;
        }
        var seen = new List<SplitRowSeen>();
        foreach (var row in SplitTunnelList.Children.OfType<SplitAppRow>())
        {
            if (row.ActualHeight <= 0 || splitSeen.Contains(row.Nid))
            {
                continue;
            }
            var top = row.TransformToVisual(SplitTunnelScroller).TransformPoint(default).Y;
            if (top + row.ActualHeight < -SplitRootMargin || top > SplitTunnelScroller.ViewportHeight + SplitRootMargin)
            {
                continue;
            }
            splitSeen.Add(row.Nid);
            var (client, scroll) = row.PathRoom;
            seen.Add(new SplitRowSeen(row.Nid, row.PathNid, client, scroll));
        }
        if (seen.Count > 0)
        {
            SplitRowsSeen?.Invoke(seen);
        }
    }

    // The section's observer has the pane for its root and no margin: it
    // reports the section each time it comes into view.
    private void CheckSplitSection()
    {
        var inView = false;
        if (IsOpen && activeSubpane is null && SettingsPane.ViewportHeight > 0 && SecSplitTunnel.ActualHeight > 0)
        {
            var top = SecSplitTunnel.TransformToVisual(SettingsPane).TransformPoint(default).Y;
            inView = top < SettingsPane.ViewportHeight && top + SecSplitTunnel.ActualHeight > 0;
        }
        if (inView && !splitSectionInView)
        {
            SplitSectionSeen?.Invoke();
        }
        splitSectionInView = inView;
    }
}
