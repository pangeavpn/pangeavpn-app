package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func TestInvokeRoundTrip(t *testing.T) {
	b := NewBus()
	b.MustHandle(ChSetWireguardMtu, func(_ context.Context, args []json.RawMessage) (any, error) {
		var mtu int
		if err := json.Unmarshal(args[0], &mtu); err != nil {
			return nil, err
		}
		return mtu - 1, nil
	})
	var got int
	if err := b.InvokeInto(context.Background(), &got, ChSetWireguardMtu, 1400); err != nil {
		t.Fatal(err)
	}
	if got != 1399 {
		t.Fatalf("got %d", got)
	}
}

func TestInvokeErrors(t *testing.T) {
	b := NewBus()
	_, err := b.Invoke(context.Background(), ChGetDoh)
	if err == nil || err.Error() != "Error invoking remote method 'pangea:getDoh': Error: No handler registered for 'pangea:getDoh'" {
		t.Fatalf("missing handler: %v", err)
	}
	b.MustHandle(ChGetDoh, func(context.Context, []json.RawMessage) (any, error) { return nil, errors.New("boom") })
	if err := b.Handle(ChGetDoh, nil); err == nil {
		t.Fatal("second handler accepted")
	}
	_, err = b.Invoke(context.Background(), ChGetDoh)
	if err == nil || err.Error() != "Error invoking remote method 'pangea:getDoh': Error: boom" {
		t.Fatalf("handler error: %v", err)
	}
	b.RemoveHandler(ChGetDoh)
	if b.Handled(ChGetDoh) {
		t.Fatal("handler not removed")
	}
	b.MustHandle(ChGetDoh, func(context.Context, []json.RawMessage) (any, error) {
		return nil, &RemoteError{Channel: ChGetDoh, Message: "bad", Name: "TypeError"}
	})
	_, err = b.Invoke(context.Background(), ChGetDoh)
	if err == nil || err.Error() != "Error invoking remote method 'pangea:getDoh': TypeError: bad" {
		t.Fatalf("named error: %v", err)
	}
}

func TestUndefinedResultIsNull(t *testing.T) {
	b := NewBus()
	b.MustHandle(ChAuthLogout, func(context.Context, []json.RawMessage) (any, error) { return nil, nil })
	raw, err := b.Invoke(context.Background(), ChAuthLogout)
	if err != nil || string(raw) != "null" {
		t.Fatalf("got %s, %v", raw, err)
	}
}

func TestSendAndUnsubscribe(t *testing.T) {
	b := NewBus()
	var seen []string
	fn := func(tag string) func(json.RawMessage) {
		return func(p json.RawMessage) { seen = append(seen, tag+string(p)) }
	}
	offA := b.On(ChUpdateError, fn("a"))
	b.On(ChUpdateError, fn("b"))
	_ = b.Send(ChUpdateError, "x")
	offA()
	offA()
	_ = b.Send(ChUpdateError, "y")
	want := []string{`a"x"`, `b"x"`, `b"y"`}
	if len(seen) != len(want) {
		t.Fatalf("seen %v", seen)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("seen %v", seen)
		}
	}
}

// The Go table must stay the channel table the TypeScript uses.
func TestChannelsMatchIPC(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "apps", "desktop", "src", "shared", "ipc.ts"))
	if err != nil {
		t.Skip("ipc.ts not found:", err)
	}
	start := regexp.MustCompile(`export const IPC_CHANNELS = \{([\s\S]*?)\} as const`).FindSubmatch(src)
	if start == nil {
		t.Fatal("IPC_CHANNELS not found")
	}
	rows := regexp.MustCompile(`(?m)^\s+\w+: "([^"]+)"`).FindAllSubmatch(start[1], -1)
	if len(rows) != len(Channels) {
		t.Fatalf("ipc.ts has %d channels, channels.go %d: regenerate it", len(rows), len(Channels))
	}
	for i, r := range rows {
		if string(r[1]) != Channels[i] {
			t.Fatalf("channel %d: ipc.ts %q, channels.go %q: regenerate it", i, r[1], Channels[i])
		}
	}
}
