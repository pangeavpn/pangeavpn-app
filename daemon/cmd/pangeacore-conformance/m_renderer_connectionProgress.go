package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"

// src/renderer/connectionProgress.ts -> daemon/internal/clientkit/view/connection_progress.go
//
// The test's scheduler and showMessage are JavaScript callbacks, so the Go
// function runs here against recording stand-ins: each scheduled timer is
// fired once to learn which message it shows, then the cleanup is run to
// learn which timers it cancels, in order. The adapter replays both on the
// real callbacks.
func init() {
	registerPure("renderer/connectionProgress.scheduleConnectionMessages", func(a []any) (any, error) {
		var messages [3]string
		if list, ok := arg(a, 0).([]any); ok {
			for i := 0; i < len(messages) && i < len(list); i++ {
				messages[i], _ = list[i].(string)
			}
		}
		var callbacks []func()
		var delays []int
		var shown string
		cancelled := []int{}
		clear := view.ScheduleConnectionMessages(messages,
			func(message string) { shown = message },
			func(callback func(), delayMs int) int {
				callbacks = append(callbacks, callback)
				delays = append(delays, delayMs)
				return len(callbacks) - 1
			},
			func(timer int) { cancelled = append(cancelled, timer) },
		)
		scheduled := []any{}
		for i, callback := range callbacks {
			callback()
			scheduled = append(scheduled, map[string]any{"delayMs": delays[i], "message": shown})
		}
		clear()
		return map[string]any{"scheduled": scheduled, "cancelled": cancelled}, nil
	})
}
