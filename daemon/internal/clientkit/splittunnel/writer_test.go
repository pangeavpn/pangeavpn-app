package splittunnel

import (
	"errors"
	"reflect"
	"sync"
	"testing"
)

type memBackend struct {
	mu      sync.Mutex
	stored  Config
	posts   []WriteBody
	failGet bool
}

func (b *memBackend) Get() (*Config, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.failGet {
		return nil, errors.New("timeout")
	}
	c := b.stored
	c.Apps = append([]string{}, b.stored.Apps...)
	c.Cidrs = append([]string{}, b.stored.Cidrs...)
	return &c, nil
}

func (b *memBackend) Set(body WriteBody, current Config) (*Result, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.posts = append(b.posts, body)
	current.Enabled, current.Apps, current.Cidrs = body.Enabled, body.Apps, body.Cidrs
	b.stored = current
	return &Result{OK: true, Config: current}, nil
}

// Each change re-reads what the one before it wrote, so overlapping edits
// land in call order and none is lost, and a failed one doesn't stop the line.
func TestWriterAppliesOverlappingEditsInOrder(t *testing.T) {
	b := &memBackend{stored: DefaultConfig()}
	w := NewWriter(b, "win32", func() []string { return []string{`C:\P\PangeaVPN.exe`} })
	outs := []<-chan Outcome{
		w.SetApp(`C:\A\a.exe`, true),
		w.SetApp(`C:\B\`, true),
		w.SetEnabled(true),
		w.SetApp(`c:\a\A.EXE`, false),
	}
	var last Outcome
	for _, out := range outs {
		last = <-out
		if last.Err != nil || !last.Result.OK {
			t.Fatalf("write failed: %+v", last)
		}
	}
	if !reflect.DeepEqual(last.Result.Config.Apps, []string{`C:\B\`}) || !last.Result.Config.Enabled {
		t.Fatalf("final config %+v", last.Result.Config)
	}
	if len(b.posts) != 4 {
		t.Fatalf("%d posts, want 4", len(b.posts))
	}

	b.failGet = true
	if o := <-w.SetEnabled(false); o.Err == nil {
		t.Fatal("a failed read did not fail the write")
	}
	b.failGet = false
	if o := <-w.SetEnabled(false); o.Err != nil || o.Result.Config.Enabled {
		t.Fatalf("the line did not survive a failure: %+v", o)
	}
	if o := <-w.SetCidrs("10.0.0.0/8, bogus"); o.Result.OK || len(o.Result.Invalid) != 1 || len(b.posts) != 5 {
		t.Fatalf("invalid range text: %+v, %d posts", o, len(b.posts))
	}
}
