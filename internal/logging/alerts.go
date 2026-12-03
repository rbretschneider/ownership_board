package logging

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/rbretschneider/ownership_board/internal/app"
	"github.com/rbretschneider/ownership_board/internal/clock"
)

// Alert settings.
const (
	// alertDedupWindow sends one push per problem per hour. A failing request
	// logs an error every few seconds; the owner needs to hear about it once
	// (2026-12-02: a full disk paged every five minutes, each push a bare
	// "request failed").
	alertDedupWindow = time.Hour
	alertTimeout     = 10 * time.Second
	alertService     = "ownership_board"
	// maxAlertDetail keeps the error text short enough to read on a phone.
	maxAlertDetail = 300
)

// AlertHandler pushes error-level log records to the operator. Each record
// is classified first: a full disk is a loud page, a transient lock is not
// pushed at all, and anything else is a quiet push carrying the real error.
// The same problem is sent at most once per dedup window. It is safe for
// concurrent use.
type AlertHandler struct {
	notifier app.Notifier
	clock    clock.Clock

	mu       sync.Mutex
	lastSent map[string]time.Time
}

// NewAlertHandler builds the alerter.
func NewAlertHandler(notifier app.Notifier, clk clock.Clock) *AlertHandler {
	return &AlertHandler{notifier: notifier, clock: clk, lastSent: map[string]time.Time{}}
}

// Wrap returns a handler that logs through next and alerts on errors.
func (a *AlertHandler) Wrap(next slog.Handler) slog.Handler {
	return alertingHandler{next: next, alerts: a}
}

// alertClass is what kind of problem an error record describes.
type alertClass int

const (
	alertIgnore   alertClass = iota // transient; the caller retries
	alertQuiet                      // worth knowing, not worth a sound
	alertDiskFull                   // the board cannot write: act now
)

// classifyAlert sorts an error record by the text of its message and error.
func classifyAlert(text string) alertClass {
	lower := strings.ToLower(text)
	switch {
	case strings.Contains(lower, "database or disk is full"), strings.Contains(lower, "no space left on device"):
		return alertDiskFull
	case strings.Contains(lower, "database is locked"), strings.Contains(lower, "sqlite_busy"):
		return alertIgnore
	}
	return alertQuiet
}

func (a *AlertHandler) alert(record slog.Record) {
	detail := errorDetail(record)
	class := classifyAlert(record.Message + " " + detail)
	if class == alertIgnore {
		return
	}
	notification, key := buildAlert(class, record.Message, detail)
	if !a.isDue(key) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), alertTimeout)
		defer cancel()
		// A failed alert cannot be logged as an error without alerting again,
		// and the record it describes is already in the log.
		_ = a.notifier.Notify(ctx, notification)
	}()
}

// buildAlert returns the push for a problem and its dedup key. A full disk is
// one problem whatever failed because of it; otherwise the log message is the
// identity, so one bug failing on many paths is one push.
func buildAlert(class alertClass, message, detail string) (app.Notification, string) {
	if class == alertDiskFull {
		return app.Notification{
			Title:    alertService + ": disk full",
			Message:  "The board's disk is full, so it cannot save anything. Free space on its host.",
			Priority: app.PriorityHigh, Tags: []string{"floppy_disk"},
		}, "disk-full"
	}
	text := message
	if detail != "" {
		text = fmt.Sprintf("%s: %s", message, detail)
	}
	return app.Notification{
		Title: alertService + " error", Message: truncate(text, maxAlertDetail),
		Priority: app.PriorityLow, Tags: []string{"warning"},
	}, "error:" + message
}

// errorDetail returns the record's "error" attribute, if any.
func errorDetail(record slog.Record) string {
	detail := ""
	record.Attrs(func(attr slog.Attr) bool {
		if attr.Key == "error" {
			detail = attr.Value.String()
			return false
		}
		return true
	})
	return detail
}

func truncate(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return text[:limit] + "…"
}

func (a *AlertHandler) isDue(key string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.clock.Now()
	for sentKey, sent := range a.lastSent {
		if now.Sub(sent) > alertDedupWindow {
			delete(a.lastSent, sentKey)
		}
	}
	if _, isRecent := a.lastSent[key]; isRecent {
		return false
	}
	a.lastSent[key] = now
	return true
}

type alertingHandler struct {
	next   slog.Handler
	alerts *AlertHandler
}

func (h alertingHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h alertingHandler) Handle(ctx context.Context, record slog.Record) error {
	if record.Level >= slog.LevelError {
		h.alerts.alert(record)
	}
	return h.next.Handle(ctx, record)
}

func (h alertingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return alertingHandler{next: h.next.WithAttrs(attrs), alerts: h.alerts}
}

func (h alertingHandler) WithGroup(name string) slog.Handler {
	return alertingHandler{next: h.next.WithGroup(name), alerts: h.alerts}
}
