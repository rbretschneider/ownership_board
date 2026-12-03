package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/rbretschneider/ownership_board/internal/domain"
)

// requeueBuildJob sends a ticket's failed board build job back to the queue.
type requeueBuildJob struct{ s Services }

func (requeueBuildJob) Definition() Definition {
	return Definition{
		Name: "requeue_build_job",
		Description: "Board manager or delegate token only, autonomous tickets only. Send a ticket's failed board build job (the Windows or Linux " +
			"verification the board runs on its build hosts, not provider CI) back to the queue after an infrastructure fix, such as a " +
			"missing SDK or a broken host, so the same commit is verified again without an empty commit. Only the job for the ticket's " +
			"newest commit, while its bundle is kept, and at most 3 runs per job. Recorded on the ticket. Never a fix for a real test " +
			"failure: the worker fixes those with a new commit.",
		InputSchema: object(map[string]any{
			"ticket_id": prop("integer", "The ticket whose failed build job to re-queue; it is recorded on its history."),
			"job_id":    prop("string", "Optional: this job id. Default: the ticket's newest failed job."),
			"reason":    prop("string", "One line: the infrastructure fix that makes a re-run worthwhile, for the ticket's history."),
		}, "ticket_id", "reason"),
	}
}

func (t requeueBuildJob) Call(ctx context.Context, actor domain.Actor, raw json.RawMessage) (string, error) {
	var args struct {
		TicketID int64  `json:"ticket_id"`
		JobID    string `json:"job_id"`
		Reason   string `json:"reason"`
	}
	if err := decodeArguments(raw, &args); err != nil {
		return "", err
	}
	if t.s.Jobs == nil {
		return "", domain.Invalidf("build jobs are not available on this board")
	}
	j, err := t.s.Jobs.Requeue(ctx, actor, args.TicketID, args.JobID, args.Reason)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Re-queued build job %s (%s, %s, run %d); recorded on #%d. Check get_verdicts later, not right away.",
		j.ID, j.Target.OS, domain.ShortSHA(j.SHA), j.Attempt, args.TicketID), nil
}
