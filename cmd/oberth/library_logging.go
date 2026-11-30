package main

import (
	"context"
	"log/slog"

	"github.com/sirupsen/logrus"
)

type libraryHandler struct{ diagnostics *libraryDiagnostics }

func (h libraryHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelWarn
}

func (h libraryHandler) Handle(context.Context, slog.Record) error {
	h.diagnostics.record()
	return nil
}

func (h libraryHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h libraryHandler) WithGroup(string) slog.Handler      { return h }

type libraryHook struct{ diagnostics *libraryDiagnostics }

func (libraryHook) Levels() []logrus.Level {
	return []logrus.Level{logrus.WarnLevel, logrus.ErrorLevel, logrus.FatalLevel, logrus.PanicLevel}
}

func (h libraryHook) Fire(entry *logrus.Entry) error {
	if entry.Level == logrus.FatalLevel || entry.Level == logrus.PanicLevel {
		h.diagnostics.fatal()
	} else {
		h.diagnostics.record()
	}
	return nil
}
