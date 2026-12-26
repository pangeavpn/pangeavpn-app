using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using PangeaVPN.Controls;
using PangeaVPN.Core;
using PangeaVPN.Theme;

namespace PangeaVPN.Views;

/// <summary>
/// The expired screen (#expiredScreen): the account has no time left. Shown,
/// filled and folded by the presenter; its buttons are wired by name.
/// </summary>
public sealed partial class ExpiredView : UserControl
{
    private static readonly string[] Buttons = ["expiredBillingBtn", "expiredRecheckBtn", "expiredDisconnectBtn", "expiredSignOutBtn"];

    public ExpiredView()
    {
        InitializeComponent();
        ExpiredTitle.DisplayScript(cssWeight: 600, normalLine: false);
        Ui.Untrack(ExpiredTitle);
    }

    /// <summary>The screen as index.ts left it.</summary>
    public void Render(UiNode screen, UiDocument d)
    {
        if (ExpiredMarkIcon.Markup is null && screen.FindClass("expired-mark")?.Elements.FirstOrDefault() is { } svg)
        {
            ExpiredMarkIcon.Markup = svg.SvgMarkup;
        }
        var kicker = Strings.Upper(screen.FindClass("expired-kicker")?.TextContent.Trim() ?? "");
        if (ExpiredKicker.Text != kicker)
        {
            ExpiredKicker.Text = kicker;
            ExpiredKicker.CharacterSpacing = 0;
            ExpiredKicker.Margin = new Thickness(0);
            ExpiredKicker.Tracked(0.16);
        }
        // --warning; on cream the darker amber that small caps stay legible in.
        ExpiredKicker.Foreground = new SolidColorBrush(ThemeManager.IsLight
            ? Windows.UI.Color.FromArgb(255, 0xb4, 0x53, 0x09)
            : ThemeManager.Token("WarningColor"));

        Text(ExpiredTitle, d["expiredTitle"]);
        Text(ExpiredBody, d["expiredBody"]);
        Text(ExpiredDate, d["expiredDate"]);
        var content = screen.FindClass("expired-content");
        // .is-compact folds the mark, .has-message the date.
        ExpiredMark.Visibility = content?.Has("is-compact") == true ? Visibility.Collapsed : Visibility.Visible;
        if (content?.Has("has-message") == true)
        {
            ExpiredDate.Visibility = Visibility.Collapsed;
        }
        if (d["expiredMessage"] is { } message)
        {
            ExpiredMessage.Text = message.TextContent;
            ExpiredMessage.Visibility = message.Has("is-shown") ? Visibility.Visible : Visibility.Collapsed;
            ExpiredMessage.Opacity = message.Has("is-refreshing") ? 0.35 : 1;
        }
        var shown = Buttons
            .Select(id => (Node: d[id], Button: FindName(char.ToUpperInvariant(id[0]) + id[1..]) as Button))
            .Where(b => b.Node is not null && b.Button is not null);
        foreach (var (node, button) in shown)
        {
            Sync(button!, node!);
        }
    }

    private static void Text(TextBlock block, UiNode? node)
    {
        block.Visibility = node is null || node.Hidden ? Visibility.Collapsed : Visibility.Visible;
        block.Text = node?.TextContent ?? "";
    }

    // A .btn-lg: its label, [hidden], and while busy its spinner, undimmed
    // (aria-busy keeps the disabled opacity off).
    private static void Sync(Button button, UiNode node)
    {
        button.Visibility = node.Hidden ? Visibility.Collapsed : Visibility.Visible;
        var label = node.TextContent.Trim();
        var busy = node.Attr("aria-busy") == "true";
        if (busy)
        {
            if (button.Content is not StackPanel)
            {
                button.Content = new StackPanel
                {
                    Orientation = Orientation.Horizontal,
                    Spacing = 8,
                    Children =
                    {
                        new Spinner { Width = 13, Height = 13, VerticalAlignment = VerticalAlignment.Center },
                        new TextBlock { Text = label, VerticalAlignment = VerticalAlignment.Center },
                    },
                };
            }
            ((TextBlock)((StackPanel)button.Content).Children[1]).Text = label;
            button.IsEnabled = true;
            button.IsHitTestVisible = false;
            // .expired-actions button[aria-busy="true"]:disabled { cursor: progress }
            CursorRoot.SetCursor(button, CssCursor.Progress);
            return;
        }
        if (button.Content as string != label)
        {
            button.Content = label;
        }
        button.IsHitTestVisible = true;
        button.IsEnabled = !node.Disabled;
        button.ClearValue(CursorRoot.CursorProperty);
    }
}
