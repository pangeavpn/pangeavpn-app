using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Input;
using PangeaVPN.Controls;
using PangeaVPN.Core;

namespace PangeaVPN.Views;

/// <summary>Send Diagnostics (#diagnosticsModal): the confirm step, then the result with its report code.</summary>
public sealed partial class DiagnosticsModalView : UserControl
{
    public DiagnosticsModalView()
    {
        InitializeComponent();
        DiagnosticsTitle.Text = Strings.T("diagnostics.title");
        DiagnosticsTitle.DisplayScript();
        DiagnosticsCode.GenericMono();
        DiagnosticsBody.Text = Strings.T("diagnostics.body");
        DiagnosticsAnonymous.Text = Strings.T("diagnostics.anonymous");
        DiagnosticsNoteLabel.Text = Strings.T("diagnostics.noteLabel");
        DiagnosticsNote.PlaceholderText = Strings.T("diagnostics.notePlaceholder");
        AutomationProperties.SetLabeledBy(DiagnosticsNote, DiagnosticsNoteLabel);
        DiagnosticsCancelBtn.Content = Strings.T("diagnostics.cancel");
        DiagnosticsDoneBtn.Content = Strings.T("diagnostics.done");
        AutomationProperties.SetName(DiagnosticsCloseBtn, Strings.T("settings.close"));
        AutomationProperties.SetLabeledBy(DiagnosticsModal, DiagnosticsTitle);
    }

    /// <summary>
    /// Opened, closed and filled by the presenter (.update-overlay.visible):
    /// its buttons only report, a click on the backdrop through <see cref="BackdropClicked"/>.
    /// </summary>
    public bool Driven { get; set; }

    /// <summary>The backdrop was clicked (driven only): a click on the overlay element itself.</summary>
    public event Action? BackdropClicked;

    /// <summary>.visible: shown as it is.</summary>
    public void Open() => Modal.Open(this, Backdrop, ShadowNear, ShadowFar);

    /// <summary>Send was pressed with the note typed so far.</summary>
    public event Action<string>? SendRequested;

    public event Action<string>? CopyCodeRequested;

    /// <summary>openDiagnosticsModal: an empty note, the confirm step.</summary>
    public void Show()
    {
        DiagnosticsNote.Text = "";
        DiagnosticsConfirm.Visibility = Visibility.Visible;
        DiagnosticsResult.Visibility = Visibility.Collapsed;
        DiagnosticsCodeBox.Visibility = Visibility.Collapsed;
        DiagnosticsCopyCodeBtn.Visibility = Visibility.Collapsed;
        DiagnosticsCopyCodeBtn.Content = Strings.T("diagnostics.copyCode");
        DiagnosticsCopyCodeBtn.IsEnabled = true;
        DiagnosticsSendBtn.IsEnabled = true;
        DiagnosticsSendBtn.Content = Strings.T("diagnostics.send");
        Modal.Open(this, Backdrop, ShadowNear, ShadowFar);
        DiagnosticsNote.Focus(FocusState.Programmatic);
    }

    /// <summary>While sending: the Send button busy.</summary>
    public void SetSending(bool sending)
    {
        DiagnosticsSendBtn.IsEnabled = !sending;
        DiagnosticsSendBtn.Content = Strings.T(sending ? "diagnostics.sending" : "diagnostics.send");
    }

    /// <summary>showDiagnosticsResult: sent with a code, or failed (rejected or unreachable).</summary>
    public void ShowResult(bool ok, string? reportCode, bool rejected = false)
    {
        DiagnosticsConfirm.Visibility = Visibility.Collapsed;
        DiagnosticsResult.Visibility = Visibility.Visible;
        if (ok)
        {
            DiagnosticsResultTitle.Text = Strings.T("diagnostics.sentTitle");
            DiagnosticsCode.Text = reportCode ?? "";
            DiagnosticsCodeBox.Visibility = Visibility.Visible;
            DiagnosticsCopyCodeBtn.Visibility = Visibility.Visible;
            DiagnosticsResultBody.Text = Strings.T("diagnostics.sentBody");
            return;
        }
        DiagnosticsResultTitle.Text = Strings.T("diagnostics.failedTitle");
        DiagnosticsCodeBox.Visibility = Visibility.Collapsed;
        DiagnosticsCopyCodeBtn.Visibility = Visibility.Collapsed;
        DiagnosticsResultBody.Text = Strings.T(rejected ? "diagnostics.rejectedBody" : "diagnostics.failedBody");
    }

    /// <summary>The toast sits behind the modal, so the copy is confirmed on the button.</summary>
    public void ConfirmCopied() => DiagnosticsCopyCodeBtn.Content = Strings.T("diagnostics.codeCopied");

    public void Hide() => Modal.Close(this);

    private void OnSend(object sender, RoutedEventArgs e)
    {
        if (!Driven)
        {
            SendRequested?.Invoke(DiagnosticsNote.Text);
        }
    }

    private void OnCopyCode(object sender, RoutedEventArgs e)
    {
        if (!Driven)
        {
            CopyCodeRequested?.Invoke(DiagnosticsCode.Text);
        }
    }

    private void OnClose(object sender, RoutedEventArgs e)
    {
        if (!Driven)
        {
            Hide();
        }
    }

    private void OnBackdropTapped(object sender, TappedRoutedEventArgs e)
    {
        if (Driven)
        {
            BackdropClicked?.Invoke();
            return;
        }
        Hide();
    }
}
