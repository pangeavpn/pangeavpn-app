// Go-backed stand-in for src/renderer/connectionProgress.ts (daemon/internal/clientkit/view/connection_progress.go).
// The callbacks stay in JavaScript: Go reports which message each timer it
// schedules shows, at what delay, and which timers its cleanup cancels.
import { goPure } from "../../goBridge.ts";

type ScheduleTimer<Timer> = (callback: () => void, delayMs: number) => Timer;
type ClearTimer<Timer> = (timer: Timer) => void;

export function scheduleConnectionMessages<Timer = ReturnType<typeof setTimeout>>(
  messages: readonly [string, string, string],
  showMessage: (message: string) => void,
  schedule: ScheduleTimer<Timer> = (callback, delayMs) => setTimeout(callback, delayMs) as Timer,
  cancel: ClearTimer<Timer> = (timer) => clearTimeout(timer as ReturnType<typeof setTimeout>)
): () => void {
  const plan = goPure<{ scheduled: { delayMs: number; message: string }[]; cancelled: number[] }>(
    "renderer/connectionProgress.scheduleConnectionMessages",
    messages
  );
  const timers = plan.scheduled.map(({ delayMs, message }) => schedule(() => showMessage(message), delayMs));
  return () => plan.cancelled.map((index) => timers[index]).forEach(cancel);
}
