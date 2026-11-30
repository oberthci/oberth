package main

import (
	"context"
	"log/slog"

	"github.com/sirupsen/logrus"
)

type libraryHandler struct {
	diagnostics *libraryDiagnostics
	cause       error
}

func (h libraryHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelWarn
}

func (h libraryHandler) Handle(_ context.Context, record slog.Record) error {
	cause := h.cause
	record.Attrs(func(attr slog.Attr) bool {
		if err, ok := attr.Value.Any().(error); ok {
			cause = err
		}
		return true
	})
	h.diagnostics.record(cause, record.Message, false)
	return nil
}

func (h libraryHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	for _, attr := range attrs {
		if err, ok := attr.Value.Any().(error); ok {
			h.cause = err
		}
	}
	return h
}

func (h libraryHandler) WithGroup(string) slog.Handler { return h }

type libraryHook struct{ diagnostics *libraryDiagnostics }

func (libraryHook) Levels() []logrus.Level {
	return []logrus.Level{logrus.WarnLevel, logrus.ErrorLevel, logrus.FatalLevel, logrus.PanicLevel}
}

func (h libraryHook) Fire(entry *logrus.Entry) error {
	cause, _ := entry.Data[logrus.ErrorKey].(error)
	h.diagnostics.record(cause, entry.Message, entry.Level <= logrus.FatalLevel)
	return nil
}
