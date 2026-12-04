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

    // Opened, closed and filled by the presenter (.update-overlay.visible).

    /// <summary>The backdrop was clicked: a click on the overlay element itself.</summary>
    public event Action? BackdropClicked;

    /// <summary>.visible: shown as it is.</summary>
    public void Open() => Modal.Open(this, Backdrop, ShadowNear, ShadowFar);

    public void Hide() => Modal.Close(this);

    private void OnBackdropTapped(object sender, TappedRoutedEventArgs e) => BackdropClicked?.Invoke();
}
