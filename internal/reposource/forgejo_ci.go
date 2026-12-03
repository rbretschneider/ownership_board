package reposource

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/rbretschneider/ownership_board/internal/domain"
	"github.com/rbretschneider/ownership_board/internal/secretbox"
)

// forgejoTaskPages bounds how far back the task fallback looks up a run or
// job: the task listing cannot fetch one by id.
const forgejoTaskPages = 3

// forgejoClosingStep is the step Forgejo appends to every job.
const forgejoClosingStep = "Complete job"

// ForgejoCI reads and acts on Forgejo (and Gitea) Actions.
//
// Current Forgejo serves runs, their jobs, job logs, re-runs, cancelling and
// runners under /actions. A run that waits for a runner shows up there with
// its queued jobs. Older servers only list action tasks (one per started
// job); there the board falls back to the task listing, and logs, re-runs,
// cancelling and runners are refused with a pointer to the web UI.
type ForgejoCI struct {
	baseURL string
	getter  jsonGetter
}

// NewForgejoCI builds the client for the instance at baseURL.
func NewForgejoCI(client *http.Client, baseURL string, token secretbox.Secret) *ForgejoCI {
	headers := map[string]string{"Authorization": "token " + token.Reveal()}
	return &ForgejoCI{baseURL: baseURL, getter: jsonGetter{http: noRedirects(client), headers: headers}}
}

// forgejoRun is one entry of /actions/runs. The repository and trigger user
// objects it also carries are not decoded.
type forgejoRun struct {
	ID           int64      `json:"id"`
	WorkflowID   string     `json:"workflow_id"`
	Event        string     `json:"event"`
	PrettyRef    string     `json:"prettyref"`
	CommitSHA    string     `json:"commit_sha"`
	EventPayload string     `json:"event_payload"`
	Status       string     `json:"status"`
	HTMLURL      string     `json:"html_url"`
	Created      time.Time  `json:"created"`
	Updated      time.Time  `json:"updated"`
	Started      *time.Time `json:"started"`
}

// forgejoJob is one entry of /actions/runs/{id}/jobs or /actions/jobs/{id}.
// Only the single-job read carries steps.
type forgejoJob struct {
	ID      int64    `json:"id"`
	RunID   int64    `json:"run_id"`
	Attempt int      `json:"attempt"`
	Name    string   `json:"name"`
	HTMLURL string   `json:"html_url"`
	RunsOn  []string `json:"runs_on"`
	Status  string   `json:"status"`
	Steps   []struct {
		Name    string     `json:"name"`
		Status  string     `json:"status"`
		Started *time.Time `json:"started"`
		Stopped *time.Time `json:"stopped"`
	} `json:"steps"`
}

type forgejoTask struct {
	ID           int64      `json:"id"`
	Name         string     `json:"name"`
	WorkflowID   string     `json:"workflow_id"`
	Event        string     `json:"event"`
	HeadBranch   string     `json:"head_branch"`
	HeadSHA      string     `json:"head_sha"`
	Status       string     `json:"status"`
	URL          string     `json:"url"`
	CreatedAt    time.Time  `json:"created_at"`
	RunStartedAt *time.Time `json:"run_started_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// Runs implements app.CIReader. With a branch, it also asks for the runs on
// the branch's current head, so a busy repository cannot push them out of
// the recent listing.
func (f *ForgejoCI) Runs(ctx context.Context, repo string, query domain.CIRunQuery) ([]domain.CIRun, error) {
	limit := clampLimit(query.Limit)
	recent, err := f.runs(ctx, repo, url.Values{"limit": {fmt.Sprint(limit)}})
	if isNotFound(err) {
		return f.taskRuns(ctx, repo, query)
	}
	if err != nil {
		return nil, err
	}
	if query.Branch != "" {
		head, err := f.BranchHead(ctx, repo, query.Branch)
		if err != nil {
			return nil, err
		}
		if head != "" {
			onHead, err := f.runs(ctx, repo, url.Values{"head_sha": {head}, "limit": {fmt.Sprint(limit)}})
			if err != nil {
				return nil, err
			}
			recent = append(recent, onHead...)
		}
	}
	seen := map[int64]bool{}
	runs := []domain.CIRun{}
	for _, run := range recent {
		if seen[run.ID] {
			continue
		}
		seen[run.ID] = true
		out := run.toRun()
		if query.Branch == "" || out.HeadBranch == query.Branch {
			runs = append(runs, out)
		}
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].ID > runs[j].ID })
	if len(runs) > limit {
		runs = runs[:limit]
	}
	return runs, nil
}

// Run implements app.CIReader.
func (f *ForgejoCI) Run(ctx context.Context, repo string, runID int64) (domain.CIRun, error) {
	var run forgejoRun
	err := f.get(ctx, repo, fmt.Sprintf("/actions/runs/%d", runID), &run)
	if isNotFound(err) {
		task, taskErr := f.findTask(ctx, repo, runID)
		if taskErr != nil {
			return domain.CIRun{}, taskErr
		}
		return task.toRun(), nil
	}
	if err != nil {
		return domain.CIRun{}, err
	}
	jobs, err := f.jobs(ctx, repo, runID)
	if err != nil {
		return domain.CIRun{}, err
	}
	out := run.toRun()
	for _, job := range jobs {
		out.Jobs = append(out.Jobs, job.toJob(run.Created))
		out.Attempt = max(out.Attempt, job.Attempt)
	}
	return out, nil
}

// Job implements app.CIReader.
func (f *ForgejoCI) Job(ctx context.Context, repo string, jobID int64) (domain.CIJob, error) {
	var job forgejoJob
	err := f.get(ctx, repo, fmt.Sprintf("/actions/jobs/%d", jobID), &job)
	if isNotFound(err) {
		task, taskErr := f.findTask(ctx, repo, jobID)
		if taskErr != nil {
			return domain.CIJob{}, taskErr
		}
		return task.toRun().Jobs[0], nil
	}
	if err != nil {
		return domain.CIJob{}, err
	}
	var run forgejoRun
	if err := f.get(ctx, repo, fmt.Sprintf("/actions/runs/%d", job.RunID), &run); err != nil {
		return domain.CIJob{}, err
	}
	return job.toJob(run.Created), nil
}

// JobLogTail implements app.CIReader. Forgejo serves the log itself, as
// plain text from the same origin, so the token stays on the request.
func (f *ForgejoCI) JobLogTail(ctx context.Context, repo string, jobID int64, maxBytes int) (string, error) {
	if err := CheckRepoName(repo); err != nil {
		return "", err
	}
	target := fmt.Sprintf("%s/api/v1/repos/%s/actions/jobs/%d/logs", f.baseURL, repo, jobID)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", providerError("could not build the request")
	}
	for key, value := range f.getter.headers {
		request.Header.Set(key, value)
	}
	response, err := f.getter.http.Do(request)
	if err != nil {
		return "", unreachable(err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxIdentityBytes))
		return "", unsupportedOnForgejo("read this job's log (it has no log yet, or this server cannot serve logs)")
	}
	if response.StatusCode/100 != 2 {
		return "", statusError(response.StatusCode)
	}
	text, err := readFailuresAndTail(io.LimitReader(response.Body, maxLogDownload), maxBytes)
	if err != nil {
		return "", unreachable(err)
	}
	return text, nil
}

// BranchHead implements app.CIReader.
func (f *ForgejoCI) BranchHead(ctx context.Context, repo, branch string) (string, error) {
	ref, err := escapeRef(branch)
	if err != nil {
		return "", err
	}
	var body struct {
		Commit struct {
			ID string `json:"id"`
		} `json:"commit"`
	}
	err = f.get(ctx, repo, "/branches/"+ref, &body)
	if isNotFound(err) {
		return "", nil
	}
	return body.Commit.ID, err
}

// PullHead implements app.CIReader.
func (f *ForgejoCI) PullHead(ctx context.Context, repo string, number int) (string, string, error) {
	var body struct {
		Head struct {
			Ref string `json:"ref"`
			SHA string `json:"sha"`
		} `json:"head"`
	}
	err := f.get(ctx, repo, fmt.Sprintf("/pulls/%d", number), &body)
	return body.Head.Ref, body.Head.SHA, err
}

// Runners implements app.CIReader. Forgejo reports a runner as active
// (running a job), idle or offline.
func (f *ForgejoCI) Runners(ctx context.Context, repo string) ([]domain.CIRunner, error) {
	var body []struct {
		Name   string   `json:"name"`
		Status string   `json:"status"`
		Labels []string `json:"labels"`
	}
	err := f.get(ctx, repo, "/actions/runners", &body)
	if isNotFound(err) {
		return nil, unsupportedOnForgejo("list runners")
	}
	if err != nil {
		return nil, err
	}
	runners := make([]domain.CIRunner, 0, len(body))
	for _, runner := range body {
		online := runner.Status == "active" || runner.Status == "idle"
		runners = append(runners, domain.CIRunner{Name: runner.Name, IsOnline: online, IsBusy: runner.Status == "active", Labels: runner.Labels})
	}
	return runners, nil
}

// RerunFailedJobs implements app.CIActions. Forgejo re-runs one job at a
// time; each re-run also re-runs the jobs that need it.
func (f *ForgejoCI) RerunFailedJobs(ctx context.Context, repo string, runID int64) error {
	jobs, err := f.jobs(ctx, repo, runID)
	if err != nil {
		return err
	}
	rerun := 0
	for _, job := range jobs {
		if _, conclusion := forgejoStatus(job.Status); conclusion.IsFailure() || conclusion == domain.CICancelled {
			if err := f.RerunJob(ctx, repo, job.ID); err != nil {
				return err
			}
			rerun++
		}
	}
	if rerun == 0 {
		return domain.Invalidf("run %d has no failed or cancelled job to re-run", runID)
	}
	return nil
}

// RerunRun implements app.CIActions.
func (f *ForgejoCI) RerunRun(ctx context.Context, repo string, runID int64) error {
	return f.post(ctx, repo, fmt.Sprintf("/actions/runs/%d/rerun", runID), "re-run runs")
}

// RerunJob implements app.CIActions. Forgejo refuses to re-run a job that
// has not finished.
func (f *ForgejoCI) RerunJob(ctx context.Context, repo string, jobID int64) error {
	return f.post(ctx, repo, fmt.Sprintf("/actions/jobs/%d/rerun", jobID), "re-run jobs")
}

// CancelRun implements app.CIActions.
func (f *ForgejoCI) CancelRun(ctx context.Context, repo string, runID int64) error {
	return f.post(ctx, repo, fmt.Sprintf("/actions/runs/%d/cancel", runID), "cancel runs")
}

func (f *ForgejoCI) runs(ctx context.Context, repo string, query url.Values) ([]forgejoRun, error) {
	var body struct {
		Runs []forgejoRun `json:"workflow_runs"`
	}
	err := f.get(ctx, repo, "/actions/runs?"+query.Encode(), &body)
	return body.Runs, err
}

func (f *ForgejoCI) jobs(ctx context.Context, repo string, runID int64) ([]forgejoJob, error) {
	var jobs []forgejoJob
	err := f.get(ctx, repo, fmt.Sprintf("/actions/runs/%d/jobs", runID), &jobs)
	return jobs, err
}

// post sends a CI action. A 404 means this server has no such API.
func (f *ForgejoCI) post(ctx context.Context, repo, path, what string) error {
	if err := CheckRepoName(repo); err != nil {
		return err
	}
	err := f.getter.post(ctx, f.baseURL+"/api/v1/repos/"+repo+path)
	if isNotFound(err) {
		return unsupportedOnForgejo(what)
	}
	return err
}

func (f *ForgejoCI) taskRuns(ctx context.Context, repo string, query domain.CIRunQuery) ([]domain.CIRun, error) {
	tasks, err := f.tasks(ctx, repo, 1, clampLimit(query.Limit))
	if err != nil {
		return nil, err
	}
	var runs []domain.CIRun
	for _, task := range tasks {
		if query.Branch == "" || task.HeadBranch == query.Branch {
			runs = append(runs, task.toRun())
		}
	}
	return runs, nil
}

func (f *ForgejoCI) tasks(ctx context.Context, repo string, page, limit int) ([]forgejoTask, error) {
	var body struct {
		Tasks []forgejoTask `json:"workflow_runs"`
	}
	err := f.get(ctx, repo, fmt.Sprintf("/actions/tasks?page=%d&limit=%d", page, limit), &body)
	return body.Tasks, err
}

func (f *ForgejoCI) findTask(ctx context.Context, repo string, id int64) (forgejoTask, error) {
	for page := 1; page <= forgejoTaskPages; page++ {
		tasks, err := f.tasks(ctx, repo, page, forgejoPageSize)
		if err != nil {
			return forgejoTask{}, err
		}
		for _, task := range tasks {
			if task.ID == id {
				return task, nil
			}
		}
		if len(tasks) < forgejoPageSize {
			break
		}
	}
	return forgejoTask{}, domain.NotFoundf("no recent action task %d in %s", id, repo)
}

func (f *ForgejoCI) get(ctx context.Context, repo, path string, out any) error {
	if err := CheckRepoName(repo); err != nil {
		return err
	}
	return f.getter.get(ctx, f.baseURL+"/api/v1/repos/"+repo+path, out)
}

func (r forgejoRun) toRun() domain.CIRun {
	status, conclusion := forgejoStatus(r.Status)
	return domain.CIRun{ID: r.ID, Workflow: r.WorkflowID, Event: r.Event, HeadBranch: r.headBranch(), HeadSHA: r.CommitSHA,
		Status: status, Conclusion: conclusion, URL: r.HTMLURL, CreatedAt: r.Created, StartedAt: r.Started, UpdatedAt: r.Updated}
}

// headBranch is the branch the run tested. A push run names it in prettyref;
// a pull request run shows "#N" there, and its head branch is in the event
// payload.
func (r forgejoRun) headBranch() string {
	if !strings.HasPrefix(r.PrettyRef, "#") {
		return r.PrettyRef
	}
	var payload struct {
		PullRequest struct {
			Head struct {
				Ref string `json:"ref"`
			} `json:"head"`
		} `json:"pull_request"`
	}
	if json.Unmarshal([]byte(r.EventPayload), &payload) != nil {
		return ""
	}
	return payload.PullRequest.Head.Ref
}

// toJob maps a job. Forgejo keeps no per-job creation time; a job is queued
// from its run's creation, so that stands in.
func (j forgejoJob) toJob(runCreated time.Time) domain.CIJob {
	status, conclusion := forgejoStatus(j.Status)
	job := domain.CIJob{ID: j.ID, RunID: j.RunID, Name: j.Name, Status: status, Conclusion: conclusion,
		Labels: j.RunsOn, CreatedAt: runCreated, URL: j.HTMLURL}
	for _, step := range j.Steps {
		if job.StartedAt == nil && step.Started != nil {
			job.StartedAt = step.Started
		}
		if step.Stopped != nil {
			job.CompletedAt = step.Stopped
		}
		// Forgejo also fails its own closing step when an earlier step
		// failed; that one says nothing new.
		if _, stepConclusion := forgejoStatus(step.Status); stepConclusion.IsFailure() &&
			(step.Name != forgejoClosingStep || len(job.FailedSteps) == 0) {
			job.FailedSteps = append(job.FailedSteps, step.Name)
		}
	}
	if status != domain.CICompleted {
		job.CompletedAt = nil
	}
	return job
}

func (t forgejoTask) toRun() domain.CIRun {
	status, conclusion := forgejoStatus(t.Status)
	job := domain.CIJob{ID: t.ID, RunID: t.ID, Name: t.Name, Status: status, Conclusion: conclusion,
		CreatedAt: t.CreatedAt, StartedAt: t.RunStartedAt, URL: t.URL}
	return domain.CIRun{ID: t.ID, Workflow: t.WorkflowID, Event: t.Event, HeadBranch: t.HeadBranch, HeadSHA: t.HeadSHA,
		Status: status, Conclusion: conclusion, URL: t.URL, CreatedAt: t.CreatedAt, StartedAt: t.RunStartedAt,
		UpdatedAt: t.UpdatedAt, Jobs: []domain.CIJob{job}}
}

// forgejoStatus maps a run, job, step or task status onto the board's
// status and conclusion.
func forgejoStatus(status string) (domain.CIStatus, domain.CIConclusion) {
	switch status {
	case "running":
		return domain.CIInProgress, ""
	case "success", "failure", "cancelled", "skipped":
		return domain.CICompleted, domain.CIConclusion(status)
	case "waiting", "blocked", "unknown", "":
		return domain.CIQueued, ""
	default:
		return domain.CICompleted, domain.CIOther
	}
}

func unsupportedOnForgejo(what string) error {
	return domain.Invalidf("this Forgejo server's API cannot %s; do it in the Forgejo web UI", what)
}
