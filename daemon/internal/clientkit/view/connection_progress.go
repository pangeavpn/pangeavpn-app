package view

// Port of src/renderer/connectionProgress.ts.

import "time"

// connectionMessageDelaysMs are the offsets, from the start of the connect,
// at which each reassurance message shows.
var connectionMessageDelaysMs = [3]int{3000, 8000, 15000}

// ScheduleConnectionMessages schedules reassurance copy at absolute offsets
// and returns one cleanup function. Timer is the scheduler's handle type, so
// cancel shares it; a front end passes its UI-thread timer here.
func ScheduleConnectionMessages[Timer any](
	messages [3]string,
	showMessage func(message string),
	schedule func(callback func(), delayMs int) Timer,
	cancel func(timer Timer),
) func() {
	timers := make([]Timer, len(connectionMessageDelaysMs))
	for index, delayMs := range connectionMessageDelaysMs {
		timers[index] = schedule(func() { showMessage(messages[index]) }, delayMs)
	}
	return func() {
		for _, timer := range timers {
			cancel(timer)
		}
	}
}

// ScheduleConnectionMessagesAfter is ScheduleConnectionMessages on Go timers
// (TS: the setTimeout default). showMessage runs on the timer's goroutine.
func ScheduleConnectionMessagesAfter(messages [3]string, showMessage func(message string)) func() {
	return ScheduleConnectionMessages(messages, showMessage,
		func(callback func(), delayMs int) *time.Timer {
			return time.AfterFunc(time.Duration(delayMs)*time.Millisecond, callback)
		},
		func(timer *time.Timer) { timer.Stop() },
	)
}
