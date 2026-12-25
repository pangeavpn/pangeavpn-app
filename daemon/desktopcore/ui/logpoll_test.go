package ui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
)

// logPollRun is a connected presenter whose getLogs is counted and answers
// one line, once.
func logPollRun(t *testing.T, storage map[string]string) (*parityRun, *int) {
	t.Helper()
	r := startParity(t, parityScenario{Name: t.Name(), Query: "state=CONNECTED", Storage: storage}, "")
	asked := 0
	r.p.bus.RemoveHandler(bridge.ChGetLogs)
	r.p.bus.MustHandle(bridge.ChGetLogs, func(_ context.Context, args []json.RawMessage) (any, error) {
		asked++
		return linesSince(args), nil
	})
	return r, &asked
}

func linesSince(args []json.RawMessage) []LogEntry {
	var since float64
	_ = json.Unmarshal(args[0], &since)
	if since > 1000 {
		return []LogEntry{}
	}
	return []LogEntry{{Ts: 1000, Level: "info", Source: "daemon", Msg: "the only line"}}
}

func (r *parityRun) setHidden(hidden bool) {
	r.l.Post(func() { r.p.SetHidden(hidden) })
	r.l.RunPending()
}

func TestLogsArePolledOnlyWhileThePaneIsOnScreen(t *testing.T) {
	r, asked := logPollRun(t, nil)
	expect := func(when string, least, most int) {
		t.Helper()
		if *asked < least || *asked > most {
			t.Errorf("%s: asked for logs %d times, want %d to %d", when, *asked, least, most)
		}
		*asked = 0
	}
	r.l.Advance(10 * time.Second)
	expect("verbose errors off", 0, 0)

	r.l.Post(func() {
		for range 5 {
			r.p.appVersionEl.Click()
		}
	})
	r.l.RunPending()
	expect("the pane appears", 1, 1)
	if got := r.p.logsEl.TextContent(); !strings.Contains(got, "the only line") {
		t.Errorf("the pane opened on %q", got)
	}
	r.l.Advance(10 * time.Second)
	expect("the pane on screen for 10 s", 4, 6)

	r.setHidden(true)
	r.l.Advance(10 * time.Second)
	expect("the window hidden", 0, 0)

	r.setHidden(false)
	expect("the window shown again", 1, 1)
}

func TestOverlappingLogRefreshesAppendALineOnce(t *testing.T) {
	r, _ := logPollRun(t, map[string]string{"pangea:verboseErrors": "1"})
	r.l.Advance(time.Second)
	release := make(chan struct{})
	r.p.bus.RemoveHandler(bridge.ChGetLogs)
	r.p.bus.MustHandle(bridge.ChGetLogs, func(_ context.Context, args []json.RawMessage) (any, error) {
		<-release
		return linesSince(args), nil
	})
	finished := make(chan struct{}, 2)
	r.l.Post(func() {
		r.p.opts.SyncBridge = false // the replies come later, as they do from the daemon
		r.p.logsCursor, r.p.logEntries = 0, nil
		for range 2 {
			r.p.async(func() { r.p.refreshLogs(); finished <- struct{}{} })
		}
	})
	r.l.RunPending()
	close(release)
	for deadline := time.Now().Add(5 * time.Second); len(finished) < 2; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the refreshes did not finish")
		}
		r.l.RunPending()
	}
	if len(r.p.logEntries) != 1 {
		t.Errorf("%d lines in the pane, want 1", len(r.p.logEntries))
	}
}

func TestTheSessionClockRestsWhileTheWindowIsHidden(t *testing.T) {
	r, _ := logPollRun(t, nil)
	r.l.Advance(5 * time.Second)
	clock := func() string { return r.p.factSessionEl.TextContent() }

	shown := clock()
	r.l.Advance(3 * time.Second)
	if clock() == shown {
		t.Fatalf("the clock stands at %q in a visible window", shown)
	}

	r.setHidden(true)
	// Away from the hidden status poll, which renders the clock with the rest.
	r.l.Post(func() { r.p.clearTimeout(r.p.pollTimer) })
	hidden := clock()
	r.l.Advance(5 * time.Second)
	if got := clock(); got != hidden {
		t.Errorf("the hidden clock moved from %q to %q", hidden, got)
	}

	r.setHidden(false)
	if got := clock(); got == hidden {
		t.Errorf("the clock still stands at %q when the window is back", got)
	}
}
