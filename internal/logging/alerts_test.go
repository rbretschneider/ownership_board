package logging

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/rbretschneider/ownership_board/internal/app"
	"github.com/rbretschneider/ownership_board/internal/clock/clocktest"
)

type recordingNotifier struct {
	mu   sync.Mutex
	sent []app.Notification
	done chan struct{}
}

func newRecordingNotifier() *recordingNotifier {
	return &recordingNotifier{done: make(chan struct{}, 100)}
}

func (r *recordingNotifier) Notify(_ context.Context, notification app.Notification) error {
	r.mu.Lock()
	r.sent = append(r.sent, notification)
	r.mu.Unlock()
	r.done <- struct{}{}
	return nil
}

// waitFor blocks until n pushes have gone out, then reports them.
func (r *recordingNotifier) waitFor(t *testing.T, n int) []app.Notification {
	t.Helper()
	for i := 0; i < n; i++ {
		select {
		case <-r.done:
		case <-time.After(2 * time.Second):
			t.Fatalf("waited for %d pushes, got %d", n, i)
		}
	}
	// Anything beyond n would be a duplicate; give it a moment to show up.
	time.Sleep(50 * time.Millisecond)
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]app.Notification(nil), r.sent...)
}

func newAlertLogger() (*slog.Logger, *recordingNotifier, *clocktest.Clock) {
	notifier := newRecordingNotifier()
	clk := clocktest.New()
	handler := NewAlertHandler(notifier, clk).Wrap(slog.NewTextHandler(io.Discard, nil))
	return slog.New(handler), notifier, clk
}

func TestDiskFullIsOneLoudPagePerHourWhateverFailed(t *testing.T) {
	logger, notifier, clk := newAlertLogger()
	logger.Error("request failed", "path", "/api/v1/settings", "error", errors.New("database or disk is full (13)"))
	logger.Error("recover offline build jobs", "error", errors.New("sqlite: commit: database or disk is full (13)"))
	clk.Advance(59 * time.Minute)
	logger.Error("request failed", "error", errors.New("database or disk is full (13)"))

	sent := notifier.waitFor(t, 1)
	if len(sent) != 1 {
		t.Fatalf("want 1 push in the hour, got %d: %+v", len(sent), sent)
	}
	if sent[0].Title != "ownership_board: disk full" || sent[0].Priority != app.PriorityHigh {
		t.Fatalf("want a high-priority disk-full page, got %+v", sent[0])
	}

	clk.Advance(2 * time.Minute)
	logger.Error("request failed", "error", errors.New("database or disk is full (13)"))
	if sent = notifier.waitFor(t, 1); len(sent) != 2 {
		t.Fatalf("want a second page after the hour, got %d", len(sent))
	}
}

func TestDatabaseLockedIsNotPushed(t *testing.T) {
	logger, notifier, _ := newAlertLogger()
	logger.Error("request failed", "error", errors.New("database is locked (5) (SQLITE_BUSY)"))
	time.Sleep(50 * time.Millisecond)
	notifier.mu.Lock()
	defer notifier.mu.Unlock()
	if len(notifier.sent) != 0 {
		t.Fatalf("want no push for a busy database, got %+v", notifier.sent)
	}
}

func TestOtherErrorsAreQuietAndCarryTheError(t *testing.T) {
	logger, notifier, _ := newAlertLogger()
	logger.Error("request failed", "path", "/a", "error", errors.New("boom one"))
	logger.Error("request failed", "path", "/b", "error", errors.New("boom two"))

	sent := notifier.waitFor(t, 1)
	if len(sent) != 1 {
		t.Fatalf("want one push per message per hour, got %d", len(sent))
	}
	if sent[0].Priority != app.PriorityLow {
		t.Fatalf("want low priority, got %d", sent[0].Priority)
	}
	if sent[0].Message != "request failed: boom one" {
		t.Fatalf("want the error in the push, got %q", sent[0].Message)
	}
}

func TestWarningsAreNeverPushed(t *testing.T) {
	logger, notifier, _ := newAlertLogger()
	logger.Warn("something odd", "error", errors.New("database or disk is full"))
	time.Sleep(50 * time.Millisecond)
	notifier.mu.Lock()
	defer notifier.mu.Unlock()
	if len(notifier.sent) != 0 {
		t.Fatalf("want no push for a warning, got %+v", notifier.sent)
	}
}
