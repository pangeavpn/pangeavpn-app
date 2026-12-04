// Go-backed stand-in for src/main/logFileSink.ts
// (daemon/desktopcore/store/logfilesink.go). Each part is sanitized here
// with logSanitize.ts (its own module) and Go formats, caps, rolls over and
// writes the file. Patching `console` is JavaScript plumbing, so
// installConsoleFileSink stays a TS wrapper around the Go-backed writer;
// the native core's equivalent is store.InstallConsoleFileSink over Go's
// log package.
import { sanitizeLog } from "../../../src/main/logSanitize.ts";
import { goPure } from "../../goBridge.ts";

export const LOG_FILE_NAME = goPure<string>("main/logFileSink.LOG_FILE_NAME");
const LEVELS = ["log", "warn", "error"] as const;

type Level = (typeof LEVELS)[number];

export function formatLogLine(level: Level, parts: readonly unknown[], at = new Date()): string {
  return goPure("main/logFileSink.formatLogLine", level, parts.map((part) => sanitizeLog(part)), at.getTime());
}

export function createLogWriter(dir: string, maxBytes?: number): (level: Level, parts: readonly unknown[]) => void {
  let dirReady = false;
  return (level, parts) => {
    let sanitized: string[];
    try {
      sanitized = parts.map((part) => sanitizeLog(part));
    } catch {
      return; // never throws, as the TS writer swallows a formatting failure
    }
    dirReady = goPure<boolean>("main/logFileSink.write", { dir, maxBytes, dirReady, level, parts: sanitized });
  };
}

export function installConsoleFileSink(dir: string, maxBytes?: number): () => void {
  const write = createLogWriter(dir, maxBytes);
  const originals = LEVELS.map((level) => {
    const original = console[level].bind(console);
    console[level] = (...args: unknown[]) => {
      original(...args);
      write(level, args);
    };
    return [level, original] as const;
  });
  return () => {
    for (const [level, original] of originals) {
      console[level] = original;
    }
  };
}
