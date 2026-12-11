package app

import (
	"io"
	"log/slog"
)

// NewLogger returns the process logger: JSON lines at the configured level.
// Logs carry client addresses and account names (docs/logging.md).
func NewLogger(w io.Writer, level slog.Leveler) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level}))
}
