package ui

import (
	"testing"
)

// Signing out keeps the remembered number, so the sign-in screen offers to erase it.
func TestForgetAccountButtonErasesTheRememberedNumber(t *testing.T) {
	r := startParity(t, parityScenario{Name: "forget account", Query: ""}, "")
	r.l.Post(func() { r.p.async(r.p.showForgetAccountBtn) })
	r.l.RunPending()
	button := r.p.forgetAccountBtn
	if button == nil || button.Parent() != r.p.cachedTokenBtn.Parent() {
		t.Fatal("no button beside the remembered number")
	}
	if got := button.TextContent(); got != "Forget this account" {
		t.Fatalf("label = %q", got)
	}
	r.l.Post(button.Click)
	r.l.RunPending()
	if len(r.err) > 0 {
		t.Fatal(r.err)
	}
	// The mock remembers nothing, so the refresh that follows hides both.
	if !button.Hidden() {
		t.Error("the button stays up with no number left")
	}
}
