package transport

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

// path scripts how one transport fares on a network, in the auto cascade's
// terms: dial is the connection to the node, handshake how long WireGuard's
// first handshake then takes, and check what the rest of the proof takes after
// it. A dial or handshake of zero never comes, so it runs into its timeout.
type path struct {
	dial, handshake time.Duration
	refused         bool          // dial fails after its duration rather than connecting
	device          time.Duration // bringing the adapter up, before the handshake wait
	check           time.Duration
}

const (
	pathTimeout = 10 * time.Second // the daemon's session and handshake waits
	pathDial    = 450 * time.Millisecond
	pathProof   = 600 * time.Millisecond
)

type timeline struct {
	winner  string
	took    time.Duration
	turns   []string // each transport verified, in order
	maxOpen int      // most dials and connections held at once, a lazy turn included
}

// runTimeline runs Race over the auto cascade in virtual time. A transport not
// in paths is dropped: its dial, or a lazy one's handshake, runs into the timeout.
func runTimeline(t *testing.T, cfg RaceConfig, paths map[string]path) (tl timeline) {
	t.Helper()
	kinds := slices.DeleteFunc(slices.Clone(AutoCascadeOrder), func(k string) bool { return k == "snowflake" })
	synctest.Test(t, func(t *testing.T) {
		sleep := func(ctx context.Context, d time.Duration) error {
			select {
			case <-time.After(d):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		open := 0
		began := time.Now()
		res, err := Race(context.Background(), len(kinds), cfg, RaceFuncs[int]{
			Lazy: func(i int) bool { return LazyDial[kinds[i]] },
			Start: func(ctx context.Context, i int) (int, error) {
				p := paths[kinds[i]]
				open++
				tl.maxOpen = max(tl.maxOpen, open)
				if LazyDial[kinds[i]] {
					return i, nil
				}
				d := p.dial
				if d == 0 {
					d, p.refused = pathTimeout, true
				}
				if err := sleep(ctx, d); err != nil {
					open--
					return 0, err
				}
				if p.refused {
					open--
					return 0, errors.New("did not connect")
				}
				return i, nil
			},
			Verify: func(ctx context.Context, i, _ int) (err error) {
				p := paths[kinds[i]]
				tl.turns = append(tl.turns, kinds[i])
				defer func() {
					if err != nil {
						open--
					}
				}()
				if err := sleep(ctx, p.device); err != nil {
					return err
				}
				wait, comes := p.handshake, p.handshake > 0
				if !comes {
					wait = pathTimeout
				}
				select {
				case <-time.After(wait):
				case <-TurnOver(ctx):
					return ErrTurnOver
				case <-ctx.Done():
					return ctx.Err()
				}
				if !comes {
					return errors.New("no handshake")
				}
				return sleep(ctx, p.check)
			},
			Discard: func(int, int) { open-- },
		})
		if err != nil {
			t.Errorf("Race: %v", err)
		}
		tl.took = time.Since(began)
		if res.Winner >= 0 {
			tl.winner = kinds[res.Winner]
		}
	})
	return tl
}

// works are paths on which every transport named connects and carries WireGuard.
func works(kinds ...string) map[string]path {
	paths := map[string]path{}
	for _, k := range kinds {
		paths[k] = path{dial: pathDial, handshake: pathProof}
	}
	return paths
}

func with(paths map[string]path, kind string, p path) map[string]path {
	paths[kind] = p
	return paths
}

// How long Automatic mode takes on networks that block some transports. The
// bounds are what each costs plus a tick or two; the comments say what it cost
// while a lazy transport kept the device for its whole handshake wait and a
// blackholed dial kept its slot.
func TestRaceTimelines(t *testing.T) {
	notLazy := []string{"hysteria2", "tuic", "naive", "anytls", "wss", "cdnws", "cdn", "tectonic"}
	refused := path{dial: 150 * time.Millisecond, refused: true}
	reset := with(works(notLazy...), "reality", refused)
	liars := map[string]path{"cloak": {handshake: 4 * time.Second}}
	for _, k := range notLazy {
		liars[k] = path{dial: pathDial} // connects, carries nothing
	}
	for _, tc := range []struct {
		name   string
		paths  map[string]path
		winner string
		within time.Duration
	}{
		{"healthy", works(AutoCascadeOrder...), "reality", 1100 * time.Millisecond},
		{"only cloak works", works("cloak"), "cloak", 3700 * time.Millisecond},
		{"reality, cloak and shadowsocks dropped", works(notLazy...), "hysteria2", 6700 * time.Millisecond}, // 23.6 s
		{"the same, with reality reset", reset, "hysteria2", 3850 * time.Millisecond},                       // 20.8 s
		{"only wss works", works("wss"), "wss", 11400 * time.Millisecond},                                   // 23.6 s
		{"only tectonic works", works("tectonic"), "tectonic", 21200 * time.Millisecond},                    // 26.6 s
		{"nothing works", nil, "", 31 * time.Second},                                                        // 33 s
		// Everything that connects carries nothing, and Cloak is slow: one of
		// them costs its whole turn, not all eight.
		{"slow cloak among transports that carry nothing", liars, "cloak", 20600 * time.Millisecond},
		{"cloak cut near its end for wss, which carries nothing",
			map[string]path{"cloak": {handshake: 8 * time.Second}, "wss": {dial: pathDial}}, "cloak", 28800 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tl := runTimeline(t, DefaultRaceConfig, tc.paths)
			t.Logf("%s after %v; turns %v", tl.winner, tl.took, tl.turns)
			if tl.winner != tc.winner || tl.took > tc.within {
				t.Fatalf("winner %q after %v, want %q within %v (turns %v)", tl.winner, tl.took, tc.winner, tc.within, tl.turns)
			}
		})
	}
}

// A cut turn goes to the best-ranked connected transport, then back to the lazy
// one for as long as it needs, ahead of the rest that connected.
func TestRaceGivesACutLazyTurnBackAfterOneOther(t *testing.T) {
	tl := runTimeline(t, DefaultRaceConfig, map[string]path{
		"reality":     {dial: 150 * time.Millisecond, refused: true},
		"cloak":       {handshake: 9 * time.Second},
		"shadowsocks": {handshake: pathProof},
		"hysteria2":   {dial: pathDial},
		"tuic":        {dial: pathDial, handshake: pathProof},
	})
	if want := []string{"cloak", "hysteria2", "cloak"}; tl.winner != "cloak" || !slices.Equal(tl.turns, want) {
		t.Fatalf("winner %q after turns %v, want cloak after %v", tl.winner, tl.turns, want)
	}
}

// One cut a transport is enough: a lazy transport that fails its full turn too
// is done, and the next lazy one gets the same treatment.
func TestRaceCutsEachLazyTurnOnce(t *testing.T) {
	carriesNothing := path{dial: pathDial}
	tl := runTimeline(t, DefaultRaceConfig, map[string]path{
		"reality": {dial: 150 * time.Millisecond, refused: true}, "hysteria2": carriesNothing, "tuic": carriesNothing,
	})
	if want := []string{"cloak", "hysteria2", "cloak", "shadowsocks", "tuic", "shadowsocks"}; tl.winner != "" || !slices.Equal(tl.turns, want) {
		t.Fatalf("winner %q after turns %v, want none after %v", tl.winner, tl.turns, want)
	}
}

// The turn covers the wait for the handshake only: neither a slow adapter
// before it nor a slow check after it costs a lazy transport its turn.
func TestRaceNeverCutsALazyTurnOutsideItsHandshakeWait(t *testing.T) {
	for name, cloak := range map[string]path{
		"slow adapter": {device: 2500 * time.Millisecond, handshake: 2 * time.Second},
		"slow check":   {handshake: 2900 * time.Millisecond, check: 5 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			tl := runTimeline(t, DefaultRaceConfig, with(works("hysteria2", "tuic"), "cloak", cloak))
			if want := []string{"cloak"}; tl.winner != "cloak" || !slices.Equal(tl.turns, want) {
				t.Fatalf("winner %q after turns %v, want cloak after one", tl.winner, tl.turns)
			}
		})
	}
}

// Dials past Grace make room for others, but never past MaxOpen: iOS's memory
// limit depends on it, and so does how a connect looks from outside. A lazy
// turn starts at its rank whatever is open, so it can be one more.
func TestRaceNeverHoldsMoreThanMaxOpen(t *testing.T) {
	for _, tc := range []struct{ inFlight, maxOpen, want int }{
		{3, 5, 5}, {3, 4, 5}, {3, 0, 4}, {2, 2, 3},
	} {
		cfg := DefaultRaceConfig
		cfg.MaxInFlight, cfg.MaxOpen = tc.inFlight, tc.maxOpen
		if tl := runTimeline(t, cfg, nil); tl.maxOpen != tc.want {
			t.Errorf("caps %d and %d: %d dials open at once, want %d", tc.inFlight, tc.maxOpen, tl.maxOpen, tc.want)
		}
	}
}
