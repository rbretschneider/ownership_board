package reposource_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rbretschneider/ownership_board/internal/domain"
	"github.com/rbretschneider/ownership_board/internal/reposource"
	"github.com/rbretschneider/ownership_board/internal/secretbox"
)

// prPayload is the event_payload string Forgejo stores on a pull request run.
const prPayload = `"{\"action\":\"opened\",\"number\":12,\"pull_request\":{\"head\":{\"ref\":\"feat/x\",\"sha\":\"abc1234def\"}}}"`

// forgejoCIServer answers like Forgejo 17's Actions API for acme/api.
func forgejoCIServer(t *testing.T, posts *[]string, logAuth *string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/repos/acme/api/actions/runs", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("head_sha") == "abc1234def" {
			// The branch head's run, also older than the recent page.
			fmt.Fprint(w, `{"total_count":1,"workflow_runs":[{"id":3,"workflow_id":"ci.yml","event":"pull_request","prettyref":"#12",
				"commit_sha":"abc1234def","event_payload":`+prPayload+`,"status":"waiting","created":"2026-11-16T08:00:00Z","updated":"2026-11-16T08:00:00Z"}]}`)
			return
		}
		fmt.Fprint(w, `{"total_count":3,"workflow_runs":[
			{"id":7,"workflow_id":"ci.yml","event":"push","prettyref":"main","commit_sha":"9999","status":"running",
			 "created":"2026-11-16T11:00:00Z","updated":"2026-11-16T11:00:00Z","repository":{"id":2,"full_name":"acme/api"}},
			{"id":5,"workflow_id":"ci.yml","event":"pull_request","prettyref":"#12","commit_sha":"abc1234def","event_payload":`+prPayload+`,
			 "status":"failure","html_url":"https://forge.test/acme/api/actions/runs/5","created":"2026-11-16T10:00:00Z","updated":"2026-11-16T10:30:00Z"},
			{"id":3,"workflow_id":"ci.yml","event":"pull_request","prettyref":"#12","commit_sha":"abc1234def","event_payload":`+prPayload+`,
			 "status":"waiting","created":"2026-11-16T08:00:00Z","updated":"2026-11-16T08:00:00Z"}]}`)
	})
	mux.HandleFunc("GET /api/v1/repos/acme/api/actions/runs/5", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"id":5,"workflow_id":"ci.yml","event":"pull_request","prettyref":"#12","commit_sha":"abc1234def",
			"event_payload":`+prPayload+`,"status":"failure","created":"2026-11-16T10:00:00Z","updated":"2026-11-16T10:30:00Z"}`)
	})
	mux.HandleFunc("GET /api/v1/repos/acme/api/actions/runs/5/jobs", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `[{"id":50,"run_id":5,"attempt":2,"name":"linux","runs_on":["self-hosted","linux"],"status":"failure"},
			{"id":51,"run_id":5,"attempt":1,"name":"asan","runs_on":["self-hosted","linux"],"status":"waiting"},
			{"id":52,"run_id":5,"attempt":1,"name":"windows","runs_on":["windows"],"status":"cancelled"},
			{"id":53,"run_id":5,"attempt":1,"name":"lint","runs_on":["linux"],"status":"success"}]`)
	})
	mux.HandleFunc("GET /api/v1/repos/acme/api/actions/jobs/50", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"id":50,"run_id":5,"attempt":2,"name":"linux","runs_on":["self-hosted","linux"],"status":"failure","steps":[
			{"number":0,"name":"Set up job","status":"success","started":"2026-11-16T10:01:00Z","stopped":"2026-11-16T10:01:05Z"},
			{"number":1,"name":"cmake --workflow","status":"failure","started":"2026-11-16T10:01:05Z","stopped":"2026-11-16T10:20:00Z"},
			{"number":2,"name":"Complete job","status":"failure","started":"2026-11-16T10:20:00Z","stopped":"2026-11-16T10:20:02Z"}]}`)
	})
	mux.HandleFunc("GET /api/v1/repos/acme/api/actions/jobs/50/logs", func(w http.ResponseWriter, r *http.Request) {
		*logAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, strings.Repeat("noise line\n", 500)+"\x1b[31merror: ctest failed\x1b[0m\n")
	})
	mux.HandleFunc("GET /api/v1/repos/acme/api/actions/runners", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `[{"id":1,"name":"linux-1","status":"active","labels":["self-hosted","linux"]},
			{"id":2,"name":"linux-2","status":"idle","labels":["linux"]},{"id":3,"name":"win","status":"offline","labels":["windows"]}]`)
	})
	mux.HandleFunc("GET /api/v1/repos/acme/api/branches/feat/x", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"name":"feat/x","commit":{"id":"abc1234def"}}`)
	})
	mux.HandleFunc("POST /api/v1/repos/acme/api/actions/{kind}/{id}/{action}", func(w http.ResponseWriter, r *http.Request) {
		*posts = append(*posts, strings.TrimPrefix(r.URL.Path, "/api/v1/repos/acme/api/actions/"))
		w.WriteHeader(http.StatusOK)
	})
	server := httptest.NewTLSServer(mux)
	t.Cleanup(server.Close)
	return server
}

func newForgejoCI(server *httptest.Server) *reposource.ForgejoCI {
	return reposource.NewForgejoCI(server.Client(), server.URL, secretbox.NewSecret("fj-token"))
}

func TestForgejoCIListsQueuedRunsOnAPullRequestBranch(t *testing.T) {
	var posts []string
	var logAuth string
	ci := newForgejoCI(forgejoCIServer(t, &posts, &logAuth))
	runs, err := ci.Runs(context.Background(), "acme/api", domain.CIRunQuery{Branch: "feat/x", Limit: 10})
	if err != nil {
		t.Fatalf("runs: %v", err)
	}
	// The push run on main is left out; the branch's runs come from the pull
	// request payload; run 3 is listed once although both listings carry it.
	if len(runs) != 2 || runs[0].ID != 5 || runs[1].ID != 3 {
		t.Fatalf("runs = %+v, want runs 5 and 3 for feat/x", runs)
	}
	if runs[0].HeadBranch != "feat/x" || runs[0].HeadSHA != "abc1234def" || runs[0].Conclusion != domain.CIFailure {
		t.Fatalf("run 5 = %+v", runs[0])
	}
	if runs[1].Status != domain.CIQueued {
		t.Fatalf("a run waiting for a runner must show as queued, got %+v", runs[1])
	}
	all, err := ci.Runs(context.Background(), "acme/api", domain.CIRunQuery{Limit: 10})
	if err != nil || len(all) != 3 || all[0].HeadBranch != "main" || all[0].Status != domain.CIInProgress {
		t.Fatalf("all runs = %+v, %v", all, err)
	}
}

func TestForgejoCIReadsARunsJobsAndAFailedStep(t *testing.T) {
	var posts []string
	var logAuth string
	ci := newForgejoCI(forgejoCIServer(t, &posts, &logAuth))
	run, err := ci.Run(context.Background(), "acme/api", 5)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(run.Jobs) != 4 || run.Attempt != 2 || run.Jobs[1].Status != domain.CIQueued || run.Jobs[1].CreatedAt.IsZero() {
		t.Fatalf("run = %+v, want four jobs, attempt 2 and a queued asan job with a queue start", run)
	}
	job, err := ci.Job(context.Background(), "acme/api", 50)
	if err != nil {
		t.Fatalf("job: %v", err)
	}
	if job.Conclusion != domain.CIFailure || len(job.FailedSteps) != 1 || job.FailedSteps[0] != "cmake --workflow" ||
		job.StartedAt == nil || job.CompletedAt == nil || job.Labels[1] != "linux" {
		t.Fatalf("job = %+v", job)
	}
}

func TestForgejoCIReadsTheLogTailWithTheToken(t *testing.T) {
	var posts []string
	var logAuth string
	ci := newForgejoCI(forgejoCIServer(t, &posts, &logAuth))
	tail, err := ci.JobLogTail(context.Background(), "acme/api", 50, 200)
	if err != nil {
		t.Fatalf("log: %v", err)
	}
	if logAuth != "token fj-token" {
		t.Fatalf("log request Authorization = %q; Forgejo serves logs from its own API", logAuth)
	}
	if !strings.HasSuffix(tail, "error: ctest failed") || strings.Contains(tail, "\x1b") || len(tail) > 200 {
		t.Fatalf("tail = %q", tail)
	}
	if _, err := ci.JobLogTail(context.Background(), "acme/api", 51, 200); err == nil {
		t.Fatal("a job without a log must explain itself, not return an empty tail")
	}
}

func TestForgejoCIRunnersAndActions(t *testing.T) {
	var posts []string
	var logAuth string
	ci := newForgejoCI(forgejoCIServer(t, &posts, &logAuth))
	runners, err := ci.Runners(context.Background(), "acme/api")
	if err != nil || len(runners) != 3 {
		t.Fatalf("runners = %+v, %v", runners, err)
	}
	if !runners[0].IsOnline || !runners[0].IsBusy || !runners[1].IsOnline || runners[1].IsBusy || runners[2].IsOnline {
		t.Fatalf("runners = %+v, want active busy, idle online, offline down", runners)
	}
	if err := ci.CancelRun(context.Background(), "acme/api", 5); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if err := ci.RerunRun(context.Background(), "acme/api", 5); err != nil {
		t.Fatalf("rerun run: %v", err)
	}
	if err := ci.RerunFailedJobs(context.Background(), "acme/api", 5); err != nil {
		t.Fatalf("rerun failed: %v", err)
	}
	want := "runs/5/cancel,runs/5/rerun,jobs/50/rerun,jobs/52/rerun"
	if strings.Join(posts, ",") != want {
		t.Fatalf("posts = %v, want %s", posts, want)
	}
}

func TestOldForgejoFallsBackToTheTaskListing(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/repos/acme/api/actions/tasks", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"workflow_runs":[{"id":9,"name":"build","head_branch":"feat/x","head_sha":"abc","status":"success",
			"created_at":"2026-11-16T10:00:00Z","updated_at":"2026-11-16T10:00:00Z"}]}`)
	})
	server := httptest.NewTLSServer(mux)
	t.Cleanup(server.Close)
	ci := newForgejoCI(server)
	runs, err := ci.Runs(context.Background(), "acme/api", domain.CIRunQuery{Branch: "feat/x"})
	if err != nil || len(runs) != 1 || runs[0].ID != 9 || runs[0].Conclusion != domain.CISuccess {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
	if run, err := ci.Run(context.Background(), "acme/api", 9); err != nil || len(run.Jobs) != 1 {
		t.Fatalf("run = %+v, %v", run, err)
	}
	if err := ci.CancelRun(context.Background(), "acme/api", 9); err == nil || !strings.Contains(err.Error(), "web UI") {
		t.Fatalf("cancel on an old server = %v, want a pointer to the web UI", err)
	}
	if _, err := ci.Runners(context.Background(), "acme/api"); err == nil {
		t.Fatal("runners on an old server must be refused")
	}
}
