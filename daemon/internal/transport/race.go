package transport

import (
	"context"
	"errors"
	"sync"
	"time"
)

// LazyDial lists the transports whose start only binds a local listener and
// dials the node once WireGuard sends its first packet. Their start proves
// nothing about the network, so the race never dials them ahead: they run at
// their turn, start and WireGuard check together.
var LazyDial = map[string]bool{"cloak": true, "shadowsocks": true}

// RaceConfig tunes Race. The zero value is not usable; see DefaultRaceConfig.
type RaceConfig struct {
	// Stagger is how long one dial gets before the next candidate starts dialling
	// alongside it. A failed dial lets the next one start straight away.
	Stagger time.Duration
	// Grace is how long a candidate still dialling keeps priority. Once it has
	// dialled this long, a lower-ranked candidate that is ready, or lazy, may
	// go ahead of it. This keeps the cascade order when the network is fine.
	Grace time.Duration
	// MaxInFlight caps candidates holding a dial or an open connection at once,
	// not counting dials past Grace: those are most likely blackholed, and would
	// keep the ranks below them from being tried until they time out.
	// The highest-ranked unresolved candidate may always start, so the cap
	// can never stall the race.
	MaxInFlight int
	// MaxOpen caps them with the dials past Grace counted, so a network that
	// blackholes everything never sees a dial per transport at once. At
	// MaxInFlight or below, a dial past Grace frees no slot.
	MaxOpen int
	// LazyTurn is how long a lazy candidate may wait for a WireGuard handshake
	// while one that has connected waits for the device. Its turn is then cut
	// (see TurnOver): the best-ranked connected candidate goes first, and the
	// lazy one goes next with no limit. Zero never cuts a turn.
	LazyTurn time.Duration
}

// DefaultRaceConfig: a reachable node finishes a TLS or QUIC dial well inside
// Grace even on a slow, lossy link, so a candidate still dialling after that
// is most likely blackholed.
var DefaultRaceConfig = RaceConfig{
	Stagger:     250 * time.Millisecond,
	Grace:       3 * time.Second,
	MaxInFlight: 3,
	MaxOpen:     5,
	LazyTurn:    3 * time.Second,
}

// ErrTurnOver is what Verify returns when TurnOver ended its wait.
var ErrTurnOver = errors.New("no wireguard handshake yet, and a connected transport is waiting its turn")

type turnKey struct{}

// raceTurn is a turn that may be cut short.
type raceTurn struct {
	waiting chan struct{} // Verify has begun waiting for the handshake
	over    chan struct{} // closed when the turn is cut
}

// TurnOver marks the start of Verify's wait for a WireGuard handshake, and
// returns a channel that closes if the race wants the device for a candidate
// that has connected. Verify should then look for the handshake once more and,
// without one, return ErrTurnOver; with one it must carry on, so a turn is
// never cut between the handshake and the end of the check. The channel is nil
// for a turn that is not to be cut, or outside a race.
func TurnOver(ctx context.Context) <-chan struct{} {
	turn, _ := ctx.Value(turnKey{}).(*raceTurn)
	if turn == nil {
		return nil
	}
	select {
	case turn.waiting <- struct{}{}:
	default:
	}
	return turn.over
}

// RaceFuncs are the per-candidate steps Race drives. i indexes the candidate list.
type RaceFuncs[T any] struct {
	// Lazy reports a candidate that is never dialled ahead (see LazyDial).
	Lazy func(i int) bool
	// Start dials candidate i. It runs concurrently with other Starts, and must
	// clean up after itself when it returns an error.
	Start func(ctx context.Context, i int) (T, error)
	// Verify brings WireGuard up over a started candidate and proves it carries
	// traffic. Calls never overlap, since there is one WireGuard device. It must
	// clean up after itself, the started transport included, when it fails. A lazy
	// candidate that returns ErrTurnOver is started and verified again later.
	Verify func(ctx context.Context, i int, v T) error
	// Discard stops a started candidate that will not be used.
	Discard func(i int, v T)
	// Fatal reports a failure that should end the whole race, such as the host
	// going offline. Optional.
	Fatal func(err error) bool
	// OnVerify is told which candidate is about to be verified. Optional.
	OnVerify func(i int)
}

// RaceResult is the outcome of a Race.
type RaceResult[T any] struct {
	// Winner indexes the verified candidate, or is -1.
	Winner int
	Value  T
	// Failures holds each candidate's error by index, nil where none was recorded.
	Failures []error
}

// ErrRaceFatal wraps the error that made Fatal end a race.
var ErrRaceFatal = errors.New("transport race aborted")

type raceStatus int

const (
	raceIdle raceStatus = iota
	raceDialling
	raceReady
	raceVerifying
	raceFailed
	raceWon
)

type racer[T any] struct {
	status    raceStatus
	startedAt time.Time
	value     T
}

type dialResult[T any] struct {
	i     int
	value T
	err   error
}

type verifyResult[T any] struct {
	i     int
	value T
	err   error
}

// raceTick bounds how late Race notices a stagger or grace deadline.
const raceTick = 25 * time.Millisecond

// Race dials candidates in parallel with staggered starts and verifies the
// started ones one at a time, in rank order once Grace allows, until one passes.
// Every dial still running when Race returns is cancelled, waited for, and discarded.
func Race[T any](ctx context.Context, n int, cfg RaceConfig, f RaceFuncs[T]) (RaceResult[T], error) {
	result := RaceResult[T]{Winner: -1, Failures: make([]error, n)}
	if n == 0 {
		return result, nil
	}
	if cfg.MaxInFlight < 1 {
		cfg.MaxInFlight = 1
	}

	raceCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	racers := make([]racer[T], n)
	dials := make(chan dialResult[T], n)
	verifies := make(chan verifyResult[T], 1)
	var wg sync.WaitGroup
	verifying := false
	var lastLaunch time.Time
	// turn is the lazy turn under way while it may still be cut, and turnFrom
	// when its handshake wait began; cut is that the last turn was. owed is the
	// candidate whose turn was cut, or -1, and passed whether a connected one has
	// gone ahead of it since.
	var turn *raceTurn
	var turnFrom time.Time
	cut := false
	owed, passed := -1, false

	defer func() {
		// Losers: cancel their dials, wait them out, and stop whatever they opened.
		cancel()
		wg.Wait()
		close(dials)
		for d := range dials {
			if d.err == nil && d.i != result.Winner {
				f.Discard(d.i, d.value)
			}
		}
		for i := range racers {
			if racers[i].status == raceReady && i != result.Winner {
				f.Discard(i, racers[i].value)
			}
		}
	}()

	// slotFree reports whether one more dial fits under both caps.
	slotFree := func(now time.Time) bool {
		open, late := 0, 0
		for i := range racers {
			switch racers[i].status {
			case raceDialling:
				open++
				if now.Sub(racers[i].startedAt) >= cfg.Grace {
					late++
				}
			case raceReady, raceVerifying:
				open++
			}
		}
		return open-late < cfg.MaxInFlight && open < max(cfg.MaxOpen, cfg.MaxInFlight)
	}
	// firstOpen is the best-ranked candidate not yet failed: the one the cascade
	// would be waiting on, and so the one always allowed to start.
	firstOpen := func() int {
		for i := range racers {
			if racers[i].status != raceFailed {
				return i
			}
		}
		return n
	}
	launch := func(i int, now time.Time) {
		racers[i].status = raceDialling
		racers[i].startedAt = now
		lastLaunch = now
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := f.Start(raceCtx, i)
			dials <- dialResult[T]{i: i, value: v, err: err}
		}()
	}
	// eligible: everything ranked above i has failed, or has been dialling past Grace.
	eligible := func(i int, now time.Time) bool {
		for j := 0; j < i; j++ {
			switch racers[j].status {
			case raceFailed:
			case raceDialling:
				if now.Sub(racers[j].startedAt) < cfg.Grace {
					return false
				}
			default:
				return false
			}
		}
		return true
	}
	// connected is the best-ranked candidate that has connected, or -1. One ranked
	// above it may still be dialling within Grace, but it had the head start.
	connected := func() int {
		for i := range racers {
			if racers[i].status == raceReady {
				return i
			}
		}
		return -1
	}
	// next is the candidate to verify now, or -1.
	next := func(now time.Time) int {
		if owed >= 0 {
			if i := connected(); i >= 0 && !passed {
				passed = true
				return i
			}
			return owed
		}
		for i := range racers {
			ready := racers[i].status == raceReady || (racers[i].status == raceIdle && f.Lazy(i))
			if ready && eligible(i, now) {
				return i
			}
		}
		return -1
	}
	verify := func(i int, v T) {
		racers[i].status = raceVerifying
		verifying = true
		if f.OnVerify != nil {
			f.OnVerify(i)
		}
		lazy := f.Lazy(i)
		verifyCtx := raceCtx
		turn, turnFrom, cut = nil, time.Time{}, false
		if lazy && i != owed && cfg.LazyTurn > 0 {
			turn = &raceTurn{waiting: make(chan struct{}, 1), over: make(chan struct{})}
			verifyCtx = context.WithValue(raceCtx, turnKey{}, turn)
		}
		if i == owed {
			owed = -1
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			var err error
			if lazy {
				// A lazy start is local-only, so it is part of its own check.
				v, err = f.Start(verifyCtx, i)
			}
			if err == nil {
				err = f.Verify(verifyCtx, i, v)
			}
			verifies <- verifyResult[T]{i: i, value: v, err: err}
		}()
	}

	ticker := time.NewTicker(raceTick)
	defer ticker.Stop()

	for {
		now := time.Now()

		// Dial ahead, in rank order, skipping lazy candidates.
		for i := range racers {
			if racers[i].status != raceIdle || f.Lazy(i) {
				continue
			}
			if i == firstOpen() {
				launch(i, now)
				continue
			}
			if !slotFree(now) || (!lastLaunch.IsZero() && now.Sub(lastLaunch) < cfg.Stagger && anyDialling(racers)) {
				break
			}
			launch(i, now)
		}

		// Verify the best-ranked candidate that may go now.
		if !verifying {
			if i := next(now); i >= 0 {
				verify(i, racers[i].value)
			}
		} else if turn != nil && !turnFrom.IsZero() && now.Sub(turnFrom) >= cfg.LazyTurn && connected() >= 0 {
			close(turn.over)
			turn, cut = nil, true
		}

		if !verifying && !anyDialling(racers) && firstOpen() == n {
			return result, nil
		}

		var waiting <-chan struct{}
		if turn != nil {
			waiting = turn.waiting
		}
		select {
		case <-waiting:
			turnFrom = time.Now()
		case <-ctx.Done():
			if verifying {
				// Verify sees the same cancellation; let it finish so the WireGuard
				// device is never left mid-bring-up, and keep a pass that landed first.
				v := <-verifies
				if v.err == nil {
					racers[v.i].status = raceWon
					result.Winner = v.i
					result.Value = v.value
					return result, nil
				}
				racers[v.i].status = raceFailed
				result.Failures[v.i] = v.err
			}
			return result, ctx.Err()
		case d := <-dials:
			if d.err != nil {
				racers[d.i].status = raceFailed
				result.Failures[d.i] = d.err
				// The slot it held is free: the next candidate need not wait out the stagger.
				lastLaunch = time.Time{}
				if f.Fatal != nil && f.Fatal(d.err) {
					return result, errors.Join(ErrRaceFatal, d.err)
				}
				continue
			}
			racers[d.i].status = raceReady
			racers[d.i].value = d.value
		case v := <-verifies:
			verifying = false
			if v.err == nil {
				racers[v.i].status = raceWon
				result.Winner = v.i
				result.Value = v.value
				return result, nil
			}
			racers[v.i].status = raceFailed
			result.Failures[v.i] = v.err
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			if f.Fatal != nil && f.Fatal(v.err) {
				return result, errors.Join(ErrRaceFatal, v.err)
			}
			if cut && errors.Is(v.err, ErrTurnOver) {
				racers[v.i].status = raceIdle
				result.Failures[v.i] = nil
				owed, passed = v.i, false
			}
		case <-ticker.C:
		}
	}
}

func anyDialling[T any](racers []racer[T]) bool {
	for i := range racers {
		if racers[i].status == raceDialling {
			return true
		}
	}
	return false
}
