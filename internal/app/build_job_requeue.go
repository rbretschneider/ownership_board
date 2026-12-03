package app

import (
	"context"

	"github.com/rbretschneider/ownership_board/internal/domain"
)

// RequeueAttempts caps how often one job runs, re-queued by hand or not: the
// build_jobs table allows attempts 1 to BuildJobAttempts.
const RequeueAttempts = BuildJobAttempts

// requeueScanLimit bounds how far back Requeue looks for the ticket's failed job.
const requeueScanLimit = 20

// Requeue sends a ticket's failed build job back to the queue after an
// infrastructure fix, and records why on the ticket's history.
//
// A job's id is derived from its commit, so a failure that had a verdict was
// returned for that commit forever: on 2026-12-03 three tickets failed
// Windows verification because the build host had no Windows SDK, and after the
// SDK was installed the only way to re-verify was an empty commit. Only the
// newest commit's job can be re-queued, and only while its bundle is retained.
// jobID picks one job; empty picks the ticket's newest failed job.
func (s *BuildJobService) Requeue(ctx context.Context, actor domain.Actor, ticketID int64, jobID, reason string) (domain.BuildJob, error) {
	var job domain.BuildJob
	if !actor.IsHuman() && !actor.ActsForTheOwner() {
		return job, domain.Forbiddenf("only a person, the board manager or a delegate token can re-queue a build job")
	}
	if ticketID <= 0 {
		return job, domain.Invalidf("ticket_id is required: every re-queue is recorded on a ticket's history")
	}
	if jobID != "" && !domain.ValidBuildJobID(jobID) {
		return job, domain.Invalidf("invalid job id")
	}
	if s.Board == nil {
		return job, domain.Conflictf("re-queueing needs the board")
	}
	note, err := ciReason(actor, reason)
	if err != nil {
		return job, err
	}
	_, err = s.Board.writer.change(ctx, actor, ticketID, func(ctx context.Context, r Repos, ticket *domain.Ticket) ([]domain.TimelineEntry, error) {
		j, err := s.requeueTarget(ctx, r, ticket.ID, jobID)
		if err != nil {
			return nil, err
		}
		_, latest, err := r.BuildJobs().CommitState(ctx, j.TicketID, j.Target, j.SHA)
		if err != nil {
			return nil, err
		}
		if latest != j.SHA {
			return nil, domain.Conflictf("job %s verified %.12s, but the ticket's newest commit is %.12s: submit that commit instead", j.ID, j.SHA, latest)
		}
		if j.Attempt >= RequeueAttempts {
			return nil, domain.Conflictf("job %s has run %d times; push a new commit instead", j.ID, j.Attempt)
		}
		if s.bundles.Verify(j.ID, j.BundleBytes, j.BundleSHA256) != nil {
			return nil, domain.Conflictf("job %s no longer has its commit bundle; push a new commit instead", j.ID)
		}
		j.Status, j.Attempt, j.Phase, j.Detail, j.Result, j.BatchID = "queued", j.Attempt+1, "", "", nil, ""
		j.HostID, j.StartedAt, j.FinishedAt, j.AssignmentReleasedAt = nil, nil, nil, nil
		if err := r.BuildJobs().Save(ctx, j); err != nil {
			return nil, err
		}
		job = j
		entry := domain.NewEntry(ticket.ID, domain.TimelineCI, actor, s.now()).WithBody(note).
			With("action", string(domain.CIActionRequeueBuild)).With("job_id", j.ID).
			With("head_sha", j.SHA).With("os", string(j.Target.OS)).With("attempt", j.Attempt)
		return []domain.TimelineEntry{entry}, nil
	})
	return job, err
}

// requeueTarget finds the failed job to re-queue on the ticket.
func (s *BuildJobService) requeueTarget(ctx context.Context, r Repos, ticketID int64, jobID string) (domain.BuildJob, error) {
	if jobID != "" {
		j, err := r.BuildJobs().Get(ctx, jobID)
		if err != nil {
			return j, err
		}
		if j.TicketID != ticketID {
			return j, domain.Invalidf("job %s belongs to #%d, not #%d", j.ID, j.TicketID, ticketID)
		}
		if j.Status != "failed" {
			return j, domain.Conflictf("job %s is %s; only a failed job can be re-queued", j.ID, j.Status)
		}
		return j, nil
	}
	jobs, err := r.BuildJobs().RecentForTicket(ctx, ticketID, requeueScanLimit)
	if err != nil {
		return domain.BuildJob{}, err
	}
	for _, j := range jobs {
		if j.Status == "failed" {
			return j, nil
		}
	}
	return domain.BuildJob{}, domain.NotFoundf("#%d has no failed build job", ticketID)
}
