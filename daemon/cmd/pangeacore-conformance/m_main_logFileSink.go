package main

import (
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// src/main/logFileSink.ts -> daemon/desktopcore/store/logfilesink.go
//
// sanitizeLog belongs to logSanitize.ts, a separate module: the adapter
// sanitizes each part with it and Go gets the resulting strings, so its
// Sanitizer here only turns them back into text.
//
// A TS log writer is a synchronous closure. Each write is one throwaway
// process, so the writer's only state (whether its directory was made) is
// handed back to the adapter and passed in again with the next write.

func sanitizedPart(part any) string {
	s, _ := part.(string)
	return s
}

func init() {
	registerPure("main/logFileSink.LOG_FILE_NAME", func([]any) (any, error) {
		return store.LogFileName, nil
	})
	registerPure("main/logFileSink.formatLogLine", func(a []any) (any, error) {
		parts, _ := arg(a, 1).([]any)
		ms, _ := arg(a, 2).(float64)
		return store.FormatLogLine(store.LogLevel(str(a, 0)), parts, time.UnixMilli(int64(ms)), sanitizedPart), nil
	})
	registerPure("main/logFileSink.write", func(a []any) (any, error) {
		m, _ := arg(a, 0).(map[string]any)
		dir, _ := m["dir"].(string)
		maxBytes := int64(store.DefaultLogMaxBytes)
		if v, ok := m["maxBytes"].(float64); ok && m["maxBytes"] != clientkit.Undefined {
			maxBytes = int64(v)
		}
		level, _ := m["level"].(string)
		parts, _ := m["parts"].([]any)
		w := store.NewLogWriter(dir, maxBytes, sanitizedPart)
		w.SetDirReady(m["dirReady"] == true)
		w.Write(store.LogLevel(level), parts)
		return w.DirReady(), nil
	})
}
