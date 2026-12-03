package app_test

import (
	"fmt"
	"testing"

	"github.com/rbretschneider/ownership_board/internal/app"
	"github.com/rbretschneider/ownership_board/internal/domain"
)

// 2026-12-03: three tickets failed Windows verification because the
// build host had no Windows SDK. After the SDK was installed, the failed
// verdicts stood for their commits, so each worker needed an empty commit.
func TestRequeueSendsAFailedJobBackAfterAnInfrastructureFix(t *testing.T) {
	f, s, m, h := jobFixture(t)
	s.Board = f.board
	host := app.AuthenticatedBuildHost{ID: h.ID}
	fail := func(id string, attempt int) {
		t.Helper()
		got, e := s.Claim(f.ctx, host)
		if e != nil || got == nil || got.ID != id {
			t.Fatal("claim", got, e)
		}
		result := `{"commands":[{"label":"package","exit_code":1,"log":"makeappx not found"}]}`
		if _, e = s.Complete(f.ctx, host, id, domain.BuildJobCompletion{Attempt: attempt, Status: "failed", Result: []byte(result)}); e != nil {
			t.Fatal("complete", e)
		}
	}
	j := submitJob(t, f, s, m)
	fail(j.ID, 1)

	if _, e := s.Requeue(f.ctx, agent, 1, "", "sdk installed"); domain.KindOf(e) != domain.KindForbidden {
		t.Fatalf("a plain worker re-queued: %v", e)
	}
	if _, e := s.Requeue(f.ctx, owner, 1, "", " "); domain.KindOf(e) != domain.KindInvalid {
		t.Fatalf("re-queued without a reason: %v", e)
	}

	got, e := s.Requeue(f.ctx, owner, 1, "", "Windows SDK installed on the build host")
	if e != nil || got.ID != j.ID || got.Status != "queued" || got.Attempt != 2 || got.Result != nil {
		t.Fatalf("requeue: %+v %v", got, e)
	}
	if _, e := s.Requeue(f.ctx, owner, 1, j.ID, "again"); domain.KindOf(e) != domain.KindConflict {
		t.Fatalf("re-queued a queued job: %v", e)
	}
	detail, e := f.board.Ticket(f.ctx, 1)
	if e != nil {
		t.Fatal(e)
	}
	last := detail.Timeline[len(detail.Timeline)-1]
	if last.Type != domain.TimelineCI || last.Data["action"] != "requeue_build" || last.Data["job_id"] != j.ID || last.Body != "Windows SDK installed on the build host" {
		t.Fatalf("history: %+v", last)
	}

	// The re-queued job runs again on its host.
	fail(j.ID, 2)

	// A newer commit makes the old job's verdict stale: verify the newer one instead.
	newer := m
	newer.SHA = fmt.Sprintf("%040x", 2)
	submitJob(t, f, s, newer)
	if _, e := s.Requeue(f.ctx, owner, 1, j.ID, "sdk installed"); domain.KindOf(e) != domain.KindConflict {
		t.Fatalf("re-queued an older commit: %v", e)
	}
}

func TestRequeueStopsAfterItsAttempts(t *testing.T) {
	f, s, m, h := jobFixture(t)
	s.Board = f.board
	host := app.AuthenticatedBuildHost{ID: h.ID}
	j := submitJob(t, f, s, m)
	for attempt := 1; attempt <= app.RequeueAttempts; attempt++ {
		if _, e := s.Claim(f.ctx, host); e != nil {
			t.Fatal(e)
		}
		if _, e := s.Complete(f.ctx, host, j.ID, domain.BuildJobCompletion{Attempt: attempt, Status: "failed", Result: []byte(`{"commands":[{"label":"test","exit_code":1,"log":"x"}]}`)}); e != nil {
			t.Fatal(e)
		}
		_, e := s.Requeue(f.ctx, owner, 1, "", "host fixed")
		if attempt < app.RequeueAttempts && e != nil {
			t.Fatalf("attempt %d: %v", attempt, e)
		}
		if attempt == app.RequeueAttempts && domain.KindOf(e) != domain.KindConflict {
			t.Fatalf("re-queued past the cap: %v", e)
		}
	}
}

func TestRequeueNeedsAFailedJob(t *testing.T) {
	f, s, m, _ := jobFixture(t)
	s.Board = f.board
	submitJob(t, f, s, m)
	if _, e := s.Requeue(f.ctx, owner, 1, "", "host fixed"); domain.KindOf(e) != domain.KindNotFound {
		t.Fatalf("re-queued with no failed job: %v", e)
	}
}
