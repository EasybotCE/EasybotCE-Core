package plugin

import (
	"context"
	"log/slog"
)

type SlogAdapter struct{ Logger *slog.Logger }

func (a SlogAdapter) Log(level, message string) {
	if a.Logger == nil {
		return
	}
	var severity slog.Level
	switch level {
	case "error":
		severity = slog.LevelError
	case "warn", "warning":
		severity = slog.LevelWarn
	case "debug":
		severity = slog.LevelDebug
	default:
		severity = slog.LevelInfo
	}
	a.Logger.Log(context.Background(), severity, message)
}
