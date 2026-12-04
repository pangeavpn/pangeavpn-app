using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media.Animation;
using PangeaVPN.Controls;
using PangeaVPN.Core;

namespace PangeaVPN.Views;

/// <summary>
/// The service-down screen (#daemonRecoveryScreen): shown when the VPN
/// service does not answer, or (setup variant) when this account may not
/// use it yet. Restart asks for administrator approval; while it runs the
/// button dims with its spinner and the signal disc pulses.
/// </summary>
public sealed partial class DaemonRecoveryView : UserControl
{
    private Storyboard? pulse;
    private bool accountSetup;

    public DaemonRecoveryView()
    {
        InitializeComponent();
        Shield.Markup = "<svg viewBox=\"0 0 96 96\" fill=\"none\"><path d=\"M48 13 22 24v20c0 18 10.8 31.5 26 38 15.2-6.5 26-20 26-38V24L48 13Z\" stroke=\"currentColor\" stroke-width=\"3\"/><path d=\"M37 36 59 58M59 36 37 58\" stroke=\"currentColor\" stroke-width=\"4\" stroke-linecap=\"round\"/></svg>";
        PermissionIcon.Markup = "<svg viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"currentColor\" stroke-width=\"1.8\" stroke-linecap=\"round\" stroke-linejoin=\"round\"><path d=\"M12 3 5 6v6c0 4.4 3 7.6 7 9 4-1.4 7-4.6 7-9V6l-7-3Z\"/><path d=\"m9.5 12 1.7 1.7 3.6-4\"/></svg>";
        // index.html writes this code untranslated.
        RecoveryCode.Text = "SERVICE / OFFLINE";
        RecoveryCode.Tracked(0.14);
        RecoveryKicker.Text = Strings.Upper(Strings.T("daemonRecovery.kicker"));
        RecoveryKicker.Tracked(0.15);
        PermissionText.Text = Strings.T("daemonRecovery.permission");
        DaemonRecoveryTitle.DisplayScript(600, normalLine: false);
        DaemonRecoveryMessage.MinBlockHeight(33.15);
        // max-width in ch of each block's own font: 12ch, 38ch, 40ch, 42ch.
        DaemonRecoveryTitle.MaxWidth = 12 * Ui.Ch(DaemonRecoveryTitle);
        DaemonRecoveryDescription.MaxWidth = 38 * Ui.Ch(DaemonRecoveryDescription);
        // A flex block: as wide as its max-width allows, not as its text.
        Permission.Width = 40 * Ui.Ch(PermissionText);
        DaemonRecoveryMessage.MaxWidth = 42 * Ui.Ch(DaemonRecoveryMessage);
        AutomationProperties.SetLabeledBy(DaemonRecoveryScreen, DaemonRecoveryTitle);
        SetAccountSetup(false);
    }

    /// <summary>Restart (or Set up account, Try again) was pressed.</summary>
    public event Action? RestartRequested;

    public bool AccountSetup => accountSetup;

    /// <summary>showDaemonRecovery: the error state with the reason under the button.</summary>
    public void Show(string reason = "")
    {
        Visibility = Visibility.Visible;
        SetWorking(false);
        DaemonRecoveryMessage.Text = reason;
        SetAccountSetup(false);
        DaemonRecoveryBtn.Focus(FocusState.Programmatic);
    }

    public void Hide()
    {
        SetWorking(false);
        Visibility = Visibility.Collapsed;
    }

    /// <summary>setDaemonRecoveryAccountSetup: the title, description and button for the setup variant.</summary>
    public void SetAccountSetup(bool setup)
    {
        accountSetup = setup;
        DaemonRecoveryTitle.Text = Strings.T(setup ? "daemonRecovery.setupTitle" : "daemonRecovery.title");
        DaemonRecoveryDescription.Text = Strings.T(setup ? "daemonRecovery.setupDescription" : "daemonRecovery.description");
        DaemonRecoveryButtonLabel.Text = Strings.T(setup ? "daemonRecovery.setupButton" : "daemonRecovery.restart");
    }

    /// <summary>[data-state=working]: the button busy and dimmed with its spinner, the disc pulsing.</summary>
    public void SetWorking(bool working)
    {
        DaemonRecoveryBtn.IsEnabled = !working;
        ButtonSpinner.Visibility = working ? Visibility.Visible : Visibility.Collapsed;
        AutomationProperties.SetItemStatus(DaemonRecoveryBtn, working ? "busy" : "");
        pulse?.Stop();
        pulse = null;
        Pulse.Opacity = 0;
        if (working)
        {
            // daemon-recovery-pulse: the ring at full strength halfway through, ease-in-out.
            var anim = Motion.Tween(Pulse, "Opacity", 1, 750, Motion.EaseInOut, from: 0);
            anim.KeyFrames.Add(new SplineDoubleKeyFrame
            {
                KeyTime = TimeSpan.FromMilliseconds(1500),
                Value = 0,
                KeySpline = new KeySpline { ControlPoint1 = new Windows.Foundation.Point(0.42, 0), ControlPoint2 = new Windows.Foundation.Point(0.58, 1) },
            });
            pulse = new Storyboard { RepeatBehavior = RepeatBehavior.Forever };
            pulse.Children.Add(anim);
            pulse.Begin();
        }
    }

    public void SetButtonLabel(string text) => DaemonRecoveryButtonLabel.Text = text;

    public void SetMessage(string text) => DaemonRecoveryMessage.Text = text;

    private void OnRestart(object sender, RoutedEventArgs e) => RestartRequested?.Invoke();
}
