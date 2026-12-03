package mcp

import (
	"testing"
	"time"

	"github.com/rbretschneider/ownership_board/internal/domain"
)

func TestJobTimingOnlySaysWaitingForQueuedJobs(t *testing.T) {
	now := time.Date(2026, 12, 3, 23, 0, 0, 0, time.UTC)
	created := now.Add(-5 * time.Hour)
	started := created.Add(90 * time.Second)
	cases := []struct {
		name string
		job  domain.CIJob
		want string
	}{
		{"queued", domain.CIJob{Status: domain.CIQueued, CreatedAt: created}, "waiting for a runner for 5h0m0s"},
		{"finished without a start time", domain.CIJob{Status: domain.CICompleted, Conclusion: domain.CISkipped, CreatedAt: created}, ""},
		{"running without a start time", domain.CIJob{Status: domain.CIInProgress, CreatedAt: created}, ""},
		{"started", domain.CIJob{Status: domain.CIInProgress, CreatedAt: created, StartedAt: &started, RunnerName: "linux-1"}, "waited 1m30s on linux-1"},
	}
	for _, c := range cases {
		if got := jobTiming(c.job, now); got != c.want {
			t.Errorf("%s: jobTiming = %q, want %q", c.name, got, c.want)
		}
	}
}
