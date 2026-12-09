package app

import (
	"context"
	"slices"
	"time"

	"github.com/rbretschneider/ownership_board/internal/domain"
)

// Long-poll limits for claiming work.
const (
	MaxClaimWaitSeconds = 600
	// claimRecheckInterval bounds how long a waiting claim sleeps without a
	// board change, so an expired lease is noticed without any event.
	claimRecheckInterval = 30 * time.Second
)

// AgentService holds the use cases only agents perform: claiming work and
// keeping or giving up a lease.
type AgentService struct {
	store    Store
	clock    Clock
	doorbell Doorbell
	writer   ticketWriter
}

// ClaimInput is a request for the next piece of work.
type ClaimInput struct {
	// Repo, when set, is the full name of the repo the agent works in. It then
	// claims that repo's tickets plus unassigned ones that still need
	// refining, since working out the repo is part of refinement.
	Repo         string
	WaitSeconds  int
	LeaseMinutes int
	// Account is the model account the agent runs on ("codex" or "claude").
	// It claims unpinned tickets plus those pinned to that account; an agent
	// that names none claims only unpinned tickets.
	Account string
}

// NewAgentService wires the service to its dependencies.
func NewAgentService(store Store, clock Clock, sink EventSink, doorbell Doorbell) *AgentService {
	return &AgentService{store: store, clock: clock, doorbell: doorbell, writer: ticketWriter{store: store, sink: sink, clock: clock}}
}

// Claim leases the most urgent claimable ticket to the agent. With a wait, it
// blocks until work appears or the wait runs out. It reports false when there
// is nothing to do.
func (s *AgentService) Claim(ctx context.Context, actor domain.Actor, input ClaimInput) (Work, bool, error) {
	request, err := s.claimRequest(ctx, actor, input)
	if err != nil {
		return Work{}, false, err
	}
	if _, _, err := s.EnsureRunnerName(ctx, actor); err != nil {
		return Work{}, false, err
	}
	listener := s.doorbell.Listen()
	defer listener.Close()
	deadline := s.clock.Now().Add(time.Duration(input.WaitSeconds) * time.Second)
	for {
		work, isClaimed, err := s.tryClaim(ctx, actor, request)
		if err != nil || isClaimed {
			return work, isClaimed, err
		}
		remaining := deadline.Sub(s.clock.Now())
		if remaining <= 0 || ctx.Err() != nil {
			return Work{}, false, nil
		}
		listener.Wait(ctx, min(remaining, claimRecheckInterval))
	}
}

// Heartbeat extends the agent's lease on a ticket it holds.
func (s *AgentService) Heartbeat(ctx context.Context, actor domain.Actor, id int64, leaseMinutes int) (TicketDetail, error) {
	duration, err := domain.LeaseDuration(leaseMinutes)
	if err != nil {
		return TicketDetail{}, err
	}
	return s.writer.change(ctx, actor, id, func(_ context.Context, _ Repos, ticket *domain.Ticket) ([]domain.TimelineEntry, error) {
		if err := requireHolder(*ticket, actor, s.clock.Now()); err != nil {
			return nil, err
		}
		if !ticket.Stage.IsAgentStage() || ticket.IsBlocked() {
			return nil, domain.Conflictf("ticket %d is no longer with an agent", ticket.ID)
		}
		return nil, ticket.Claim(actor.Name, duration, s.clock.Now())
	})
}

// Release gives up the agent's lease so another session may claim the ticket.
func (s *AgentService) Release(ctx context.Context, actor domain.Actor, id int64) (TicketDetail, error) {
	return s.writer.change(ctx, actor, id, func(_ context.Context, _ Repos, ticket *domain.Ticket) ([]domain.TimelineEntry, error) {
		if err := requireHolder(*ticket, actor, s.clock.Now()); err != nil {
			return nil, err
		}
		ticket.Release(s.clock.Now())
		entry := domain.NewEntry(ticket.ID, domain.TimelineReleased, actor, ticket.UpdatedAt)
		return []domain.TimelineEntry{entry}, nil
	})
}

// Brief renders the brief for a ticket without claiming it.
func (s *AgentService) Brief(ctx context.Context, id int64) (string, error) {
	var brief string
	err := s.store.Read(ctx, func(repos Repos) error {
		ticket, err := repos.Tickets().Get(ctx, id)
		if err != nil {
			return err
		}
		detail, err := loadDetail(ctx, repos, ticket)
		if err != nil {
			return err
		}
		input, err := briefInput(ctx, repos, detail, "", s.clock.Now())
		brief = RenderBrief(input)
		return err
	})
	return brief, err
}

// claimRequest is a validated ClaimInput.
type claimRequest struct {
	filter  TicketFilter
	lease   time.Duration
	account domain.Account
}

// filterFor widens a repo-scoped claim to unassigned tickets being refined,
// and keeps account-pinned tickets for agents on that account where the
// model's own abilities matter: claiming from Ready, design and build. Anyone
// may refine a pinned ticket's spec or deploy it.
func (r claimRequest) filterFor(stage domain.Stage) TicketFilter {
	filter := r.filter
	filter.IncludeUnassigned = filter.IsScoped && stage == domain.StageRefine
	if stage == domain.StageReady || stage == domain.StageDesign || stage == domain.StageBuild {
		filter.FilterAccount, filter.Account = true, r.account
	}
	return filter
}

func (s *AgentService) claimRequest(ctx context.Context, actor domain.Actor, input ClaimInput) (claimRequest, error) {
	if !actor.IsAgent() {
		return claimRequest{}, domain.Forbiddenf("only an agent token can claim work")
	}
	if input.WaitSeconds < 0 || input.WaitSeconds > MaxClaimWaitSeconds {
		return claimRequest{}, domain.Invalidf("wait_seconds must be between 0 and %d", MaxClaimWaitSeconds)
	}
	lease, err := domain.LeaseDuration(input.LeaseMinutes)
	if err != nil {
		return claimRequest{}, err
	}
	account, err := domain.ParseAccount(input.Account)
	if err != nil {
		return claimRequest{}, err
	}
	filter, err := s.repoFilter(ctx, input.Repo)
	return claimRequest{filter: filter, lease: lease, account: account}, err
}

func (s *AgentService) repoFilter(ctx context.Context, fullName string) (TicketFilter, error) {
	if fullName == "" {
		return TicketFilter{}, nil
	}
	var matches []domain.Repo
	err := s.store.Read(ctx, func(repos Repos) error {
		var err error
		matches, err = repos.CodeRepos().ByFullName(ctx, fullName)
		return err
	})
	if err != nil {
		return TicketFilter{}, err
	}
	if len(matches) == 0 {
		return TicketFilter{}, domain.NotFoundf("repo %q is not on the board; sync repos or add it in Settings", fullName)
	}
	filter := TicketFilter{IsScoped: true}
	for _, repo := range matches {
		filter.RepoIDs = append(filter.RepoIDs, repo.ID)
	}
	return filter, nil
}

func (s *AgentService) tryClaim(ctx context.Context, actor domain.Actor, request claimRequest) (Work, bool, error) {
	var work Work
	var events []Event
	isClaimed := false
	err := s.store.Write(ctx, func(repos Repos) error {
		ticket, isFound, err := s.nextClaimable(ctx, repos, request)
		if err != nil || !isFound {
			return err
		}
		action, _, _ := domain.ActionFor(ticket.Stage)
		var detail TicketDetail
		detail, events, err = s.writer.apply(ctx, repos, &ticket, s.claimChange(actor, request.lease))
		if err != nil {
			return err
		}
		input, err := briefInput(ctx, repos, detail, action, s.clock.Now())
		work = Work{Action: action, Ticket: detail, Repo: input.Repo, Brief: RenderBrief(input)}
		isClaimed = true
		return err
	})
	if err != nil {
		return Work{}, false, err
	}
	s.writer.sink.Publish(ctx, events)
	return work, isClaimed, nil
}

// nextClaimable runs inside the claim's write transaction, so the in-flight
// count and the claim cannot race another claim.
func (s *AgentService) nextClaimable(ctx context.Context, repos Repos, request claimRequest) (domain.Ticket, bool, error) {
	settings, err := loadSettings(ctx, repos)
	if err != nil {
		return domain.Ticket{}, false, err
	}
	for _, stage := range domain.ClaimOrder {
		filter := request.filterFor(stage)
		filter.ExcludeWindowsWaiting = !settings.WindowsRunnerEnabled && stage == domain.StageBuild
		// A worker releases a build while its Windows job runs (2026-11-12: two
		// workers each held a lease for an hour waiting on the build server while
		// a bug that repairs main sat unclaimed). It comes back once the job reports.
		filter.ExcludeBuildingOnHost = stage == domain.StageBuild
		if stage == domain.StageReady {
			full, err := autonomousFullRepos(ctx, repos, settings)
			if err != nil {
				return domain.Ticket{}, false, err
			}
			filter.AutonomousFullRepoIDs = full
		}
		// Requested deployments go in rank order. Every other stage shares the workers
		// across repos (2026-12-03, owner: one repo took every worker while two others
		// "have been festering for days"): of the first fairCandidates in rank order, the
		// one whose repo has the fewest tickets held by a worker goes first.
		limit := fairCandidates
		if stage == domain.StageDeploying {
			limit = 1
		}
		var candidates []domain.Ticket
		for len(candidates) < limit {
			ticket, isFound, err := repos.Tickets().NextClaimable(ctx, stage, filter, s.clock.Now())
			if err != nil {
				return domain.Ticket{}, false, err
			}
			if !isFound {
				break
			}
			candidates = append(candidates, ticket)
			filter.ExcludeIDs = append(filter.ExcludeIDs, ticket.ID)
		}
		if len(candidates) == 0 {
			continue
		}
		pool := candidates
		if stage == domain.StageBuild {
			// Builds: one sharing files with a build under way waits, and a hot ticket
			// (HotBuildAttempts or more passes at the code) goes before the rest.
			pool, err = startableBuilds(ctx, repos, candidates)
			if err != nil {
				return domain.Ticket{}, false, err
			}
			if len(pool) == 0 {
				continue
			}
		}
		leased, err := repos.Tickets().LeasedByRepo(ctx, s.clock.Now())
		if err != nil {
			return domain.Ticket{}, false, err
		}
		return fairest(pool, leased), true, nil
	}
	return domain.Ticket{}, false, nil
}

// fairCandidates bounds how many claimable tickets of one stage a claim weighs
// across repos (and so how many held-back builds it looks past).
const fairCandidates = 20

// startableBuilds drops the builds held back for sharing files with a build
// under way and, when any is hot, keeps only the hot ones, in rank order.
func startableBuilds(ctx context.Context, repos Repos, candidates []domain.Ticket) ([]domain.Ticket, error) {
	var startable, hot []domain.Ticket
	for _, ticket := range candidates {
		held, err := heldByOverlap(ctx, repos, ticket)
		if err != nil {
			return nil, err
		}
		if held {
			continue
		}
		isHotTicket, err := isHot(ctx, repos, ticket.ID)
		if err != nil {
			return nil, err
		}
		if isHotTicket {
			hot = append(hot, ticket)
		}
		startable = append(startable, ticket)
	}
	if len(hot) > 0 {
		return hot, nil
	}
	return startable, nil
}

// fairest picks the ticket whose repo has the fewest tickets held by a worker,
// the earliest in rank order on a tie. pool is in rank order and not empty.
func fairest(pool []domain.Ticket, leased map[int64]int) domain.Ticket {
	best := pool[0]
	for _, ticket := range pool[1:] {
		if leased[ticket.RepoID] < leased[best.RepoID] {
			best = ticket
		}
	}
	return best
}

// HotBuildAttempts is the build-attempt count (the card's Build badge) at which a ticket
// jumps the build queue and the Windows build-host queue (2026-11-13, owner: "when tasks
// are at double digit kickbacks, that needs to get some priority and get its ass to
// merge"). A ticket that has looped this long has spent the most, and every hour it waits
// main moves again and costs it another conflict round.
const HotBuildAttempts = 10

// isHot reports whether a ticket has reached HotBuildAttempts.
func isHot(ctx context.Context, repos Repos, ticketID int64) (bool, error) {
	entries, err := repos.Timeline().ForTicket(ctx, ticketID)
	if err != nil {
		return false, err
	}
	return domain.CountStageAttempts(entries).Build >= HotBuildAttempts, nil
}

// heldByOverlap reports whether a build that has not started yet shares
// files with a build already under way in its repo (one with a branch, or
// an open pull request), or with an unstarted build ahead of it in claim
// order. The first build to start goes on; the other waits until it merges,
// so the two never conflict, and the oldest waiting build keeps its turn. A
// started build is never held back, so held tickets only ever wait on work
// that can finish.
func heldByOverlap(ctx context.Context, repos Repos, ticket domain.Ticket) (bool, error) {
	holders, err := overlapHolders(ctx, repos, ticket)
	return len(holders) > 0, err
}

// overlapHolders lists, in id order, the builds that hold ticket back under
// heldByOverlap's rule, so the board can say which tickets it waits for.
func overlapHolders(ctx context.Context, repos Repos, ticket domain.Ticket) ([]int64, error) {
	// A bug is never held back: it repairs main, and the stories it shares
	// files with are often waiting on that repair to merge (2026-11-12: #160
	// waited behind PRs that could not pass until #160 landed).
	if ticket.IsHealthCheck || ticket.Kind == domain.KindBug || ticket.RepoID == 0 || ticket.Branch != "" || ticket.PRURL != "" {
		return nil, nil
	}
	repo, err := repos.CodeRepos().Get(ctx, ticket.RepoID)
	if err != nil {
		return nil, err
	}
	mine := domain.DesignFiles(ticket.Design, repo.OverlapIgnore...)
	if len(mine) == 0 {
		return nil, nil
	}
	mineAppend := domain.AppendOnlyFiles(ticket.Design)
	all, err := repos.Tickets().List(ctx, TicketFilter{IsScoped: true, RepoIDs: []int64{ticket.RepoID}})
	if err != nil {
		return nil, err
	}
	var designs []map[string]bool
	underWay := map[int64]map[string]bool{}
	for _, other := range all {
		if other.Design == "" || other.RepoID != ticket.RepoID {
			continue
		}
		files := domain.DesignFiles(other.Design, repo.OverlapIgnore...)
		designs = append(designs, files)
		if other.ID == ticket.ID {
			continue
		}
		started := (other.Stage == domain.StageBuild && other.Branch != "") || other.Stage == domain.StagePR
		if started || waitsAhead(other, ticket) {
			// A file both designs only append to merges mechanically: not an overlap.
			blocking := map[string]bool{}
			theirAppends := domain.AppendOnlyFiles(other.Design)
			for file := range files {
				if !(mineAppend[file] && theirAppends[file]) {
					blocking[file] = true
				}
			}
			underWay[other.ID] = blocking
		}
	}
	hubs := domain.HubFiles(designs)
	stalled, err := stalledIDs(ctx, repos, all)
	if err != nil {
		return nil, err
	}
	var holders []int64
	for id, files := range underWay {
		if stalled[id] {
			continue
		}
		if len(domain.SharedFiles(mine, files, hubs)) > 0 {
			holders = append(holders, id)
		}
	}
	slices.Sort(holders)
	return holders, nil
}

// stalledIDs marks the tickets that cannot finish for now: blocked, waiting on
// an unanswered question, or waiting on an unfinished dependency. Such a build
// never holds another back (2026-11-20: makercad #218 started before its
// prerequisite #217, stopped on a question, and held #217 back on shared files
// for 11 hours, so neither moved; 2026-11-21: started #218 and #239 waited on
// #246 through depends_on while holding #246 back on shared files).
func stalledIDs(ctx context.Context, repos Repos, tickets []domain.Ticket) (map[int64]bool, error) {
	open, err := repos.Questions().OpenCounts(ctx)
	if err != nil {
		return nil, err
	}
	waiting, err := repos.Relations().Waiting(ctx)
	if err != nil {
		return nil, err
	}
	stalled := map[int64]bool{}
	for _, t := range tickets {
		if t.IsBlocked() || open[t.ID] > 0 || len(waiting[t.ID]) > 0 {
			stalled[t.ID] = true
		}
	}
	return stalled, nil
}

// waitsAhead reports whether other is a build that has not started yet and
// comes before ticket in claim order (rank, then id). An overlapping build
// behind it waits too, so a held build is not overtaken forever by newer
// builds that share its files. Blocked and health-check builds never hold
// others back.
func waitsAhead(other, ticket domain.Ticket) bool {
	if other.Stage != domain.StageBuild || other.Branch != "" || other.PRURL != "" || other.IsBlocked() || other.IsHealthCheck {
		return false
	}
	return other.Rank < ticket.Rank || (other.Rank == ticket.Rank && other.ID < ticket.ID)
}

// autonomousFullRepos lists the repos (0 for tickets without one) that have as
// many autonomous tickets in design or build as the board allows per repo.
// Only a claim from Ready puts an autonomous ticket in flight, so only that
// claim is held back; one already in flight can always be picked up again.
// The limit is per repo (2026-12-03, owner: "Cap each repo at x inflight"), so
// one busy repo no longer keeps every other repo's tickets in Ready.
func autonomousFullRepos(ctx context.Context, repos Repos, settings domain.BoardSettings) ([]int64, error) {
	inFlight, err := repos.Tickets().InFlightAutonomousByRepo(ctx)
	if err != nil {
		return nil, err
	}
	var full []int64
	for repo, n := range inFlight {
		if n >= settings.AutonomousInFlightCap {
			full = append(full, repo)
		}
	}
	slices.Sort(full)
	return full, nil
}

// claimChange moves the ticket to the stage its action works in, then leases
// it. The move comes first because a stage change drops any lease.
func (s *AgentService) claimChange(actor domain.Actor, lease time.Duration) ticketChange {
	return func(ctx context.Context, repos Repos, ticket *domain.Ticket) ([]domain.TimelineEntry, error) {
		action, workStage, _ := domain.ActionFor(ticket.Stage)
		var entries []domain.TimelineEntry
		if workStage != ticket.Stage {
			moved, err := changeStage(ctx, repos, ticket, workStage, actor, s.clock)
			if err != nil {
				return nil, err
			}
			entries = moved
		}
		if err := ticket.Claim(actor.Name, lease, s.clock.Now()); err != nil {
			return nil, err
		}
		claimed := domain.NewEntry(ticket.ID, domain.TimelineClaimed, actor, ticket.UpdatedAt).With("action", string(action))
		return append([]domain.TimelineEntry{claimed}, entries...), nil
	}
}

// briefInput gathers what the brief needs: the ticket's repo, or every active
// repo when it has none so the agent can work out which one is meant.
func briefInput(ctx context.Context, repos Repos, detail TicketDetail, action domain.WorkAction, now time.Time) (BriefInput, error) {
	input := BriefInput{Detail: detail, Action: action, Now: now}
	holder, err := leaseHolderLabel(ctx, repos, detail.Ticket)
	if err != nil {
		return BriefInput{}, err
	}
	input.LeaseHolder = holder
	if detail.Ticket.RepoID == 0 {
		known, err := repos.CodeRepos().List(ctx)
		input.KnownRepos = activeRepos(known)
		return input, err
	}
	repo, err := repos.CodeRepos().Get(ctx, detail.Ticket.RepoID)
	if err != nil {
		return BriefInput{}, err
	}
	input.Repo = &repo
	return input, nil
}

func activeRepos(all []domain.Repo) []domain.Repo {
	active := make([]domain.Repo, 0, len(all))
	for _, repo := range all {
		if !repo.IsArchived && !repo.IsMissing() {
			active = append(active, repo)
		}
	}
	return active
}

func requireHolder(ticket domain.Ticket, actor domain.Actor, now time.Time) error {
	if !actor.IsAgent() {
		return domain.Forbiddenf("only an agent token holds leases")
	}
	if !ticket.IsLeased(now) || ticket.Lease.Holder != actor.Name {
		return domain.Conflictf("%s does not hold the lease on ticket %d; claim it again", actor.Name, ticket.ID)
	}
	return nil
}

// RecordUsage stores the token usage of one model call made for a ticket.
// No lease is needed: a reporter may send usage after the call's worker has
// moved on, and a call key already recorded is ignored, so resending is safe.
// It returns the ticket's usage including the report.
func (s *AgentService) RecordUsage(ctx context.Context, actor domain.Actor, report domain.UsageReport) (domain.TokenUsage, error) {
	report.ReportedBy = actor.Name
	report.ReportedAt = s.clock.Now()
	if err := report.Validate(); err != nil {
		return domain.TokenUsage{}, err
	}
	var usage domain.TokenUsage
	err := s.store.Write(ctx, func(repos Repos) error {
		if _, err := repos.Tickets().Get(ctx, report.TicketID); err != nil {
			return err
		}
		if _, err := repos.Usage().Record(ctx, report); err != nil {
			return err
		}
		var err error
		usage, err = repos.Usage().ForTicket(ctx, report.TicketID)
		return err
	})
	return usage, err
}

// SetWorkModel records the actual worker model, independently of the coordinator token.
func (s *AgentService) SetWorkModel(ctx context.Context, actor domain.Actor, id int64, model string) (TicketDetail, error) {
	text, err := domain.RequireText("model", model, 120)
	if err != nil {
		return TicketDetail{}, err
	}
	if err := rejectHiddenFromAgent(actor, map[string]string{"model": text}); err != nil {
		return TicketDetail{}, err
	}
	return s.writer.change(ctx, actor, id, func(_ context.Context, _ Repos, ticket *domain.Ticket) ([]domain.TimelineEntry, error) {
		if err := requireHolder(*ticket, actor, s.clock.Now()); err != nil {
			return nil, err
		}
		if ticket.WorkModel == text {
			return nil, nil
		}
		ticket.WorkModel = text
		ticket.UpdatedAt = s.clock.Now()
		entry := domain.NewEntry(ticket.ID, domain.TimelineEdited, actor, ticket.UpdatedAt).With("fields", []string{"working model"}).With("model", text)
		return []domain.TimelineEntry{entry}, nil
	})
}
