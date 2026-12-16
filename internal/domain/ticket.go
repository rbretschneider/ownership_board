package domain

import (
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Ticket is a story or bug moving across the board. Its Stage is the source of
// truth for where it is; Lane is derived from the stage and only ever set by
// setStage.
type Ticket struct {
	ID            int64
	RepoID        int64
	Kind          Kind
	Title         string
	Body          string
	Spec          string
	Design        string
	Lane          Lane
	Stage         Stage
	Rank          float64
	PRURL         string
	Branch        string
	Lease         *Lease
	WorkModel     string
	BlockedReason string
	// Account pins the ticket to one model account; AccountAny leaves it open.
	Account Account
	// Revisions count saves of the spec and design; approvals record which
	// revision the owner signed off, so a later edit needs a new approval.
	SpecRevision           int
	DesignRevision         int
	ApprovedSpecRevision   int
	ApprovedDesignRevision int
	// IsAutonomous means the owner wants a pull request with no stops: no
	// checkpoints, and agents decide instead of asking. A delegate agent files
	// one with a spec agreed in a chat, or a person starts one on autopilot;
	// only a person changes the flag afterwards.
	IsAutonomous bool
	// IsHealthCheck identifies a scheduled architecture review. The sequence
	// orders an ordinary ticket's first completion within its current repo.
	IsHealthCheck            bool
	HealthCheckMergeSequence int64
	CreatedBy                string
	CreatedAt                time.Time
	UpdatedAt                time.Time
	LaneChangedAt            time.Time
	// ArchivedAt is when a person took the deployed ticket off the board; zero
	// when nobody did.
	ArchivedAt time.Time
}

// TicketDraft is the input for a new ticket. Every ticket starts in Todo,
// being refined: nobody, agent or person, can create one further along.
type TicketDraft struct {
	RepoID int64
	Kind   string
	Title  string
	Body   string
	// DependsOn lists tickets in the same repo the new ticket waits for.
	DependsOn []int64
	// IsAutonomous starts the ticket on autopilot: refined, designed and built
	// with no checkpoints or questions, straight to a pull request. Only a
	// person may set it, and it needs a repo: the owner skips the checkpoints
	// for that repo.
	IsAutonomous bool
	// Account pins the ticket to one model account ("", "codex" or "claude").
	Account string
}

// AutonomousDraft is a ticket whose spec the owner already agreed in a chat
// with a delegate agent. It needs a repo, because the repo is part of what
// was agreed.
type AutonomousDraft struct {
	TicketDraft
	Spec string
	// Files are the repo paths the work expects to change. The board manager
	// must name them, so the board can refuse a ticket that duplicates open
	// work (see ManagerFilingOverlap).
	Files []string
}

// TicketEdit lists the fields to change; nil leaves a field as it is.
type TicketEdit struct {
	RepoID       *int64
	Kind         *string
	Title        *string
	Body         *string
	PRURL        *string
	Branch       *string
	IsAutonomous *bool
	// Account changes the ticket's account pin ("", "codex" or "claude").
	Account *string
}

// NewTicket validates a draft and returns an unsaved ticket in todo/refine.
func NewTicket(draft TicketDraft, actor Actor, now time.Time) (Ticket, error) {
	if draft.RepoID < 0 {
		return Ticket{}, Invalidf("repo_id must be positive")
	}
	kind, err := ParseKind(draft.Kind)
	if err != nil {
		return Ticket{}, err
	}
	title, err := RequireText("title", draft.Title, MaxTitleLength)
	if err != nil {
		return Ticket{}, err
	}
	body, err := LimitText("body", strings.TrimSpace(draft.Body), MaxBodyLength)
	if err != nil {
		return Ticket{}, err
	}
	if draft.IsAutonomous && actor.IsAgent() {
		return Ticket{}, Forbiddenf("only a person can start a ticket on autopilot; an agent files an autonomous ticket with its agreed spec")
	}
	if draft.IsAutonomous && draft.RepoID == 0 {
		return Ticket{}, Invalidf("choose a repo to start a ticket on autopilot")
	}
	account, err := ParseAccount(draft.Account)
	if err != nil {
		return Ticket{}, err
	}
	return Ticket{
		RepoID: draft.RepoID, Kind: kind, Title: title, Body: body, Lane: LaneTodo, Stage: StageRefine,
		IsAutonomous: draft.IsAutonomous, Account: account,
		CreatedBy: actor.Name, CreatedAt: now, UpdatedAt: now, LaneChangedAt: now,
	}, nil
}

// NewAutonomousTicket returns an unsaved ticket that starts Ready with its
// spec approved as revision 1. Only a delegate agent may file one: its token
// stands for the owner's yes in the chat where the spec was agreed.
func NewAutonomousTicket(draft AutonomousDraft, actor Actor, now time.Time) (Ticket, error) {
	if !actor.MayFileAutonomous() {
		return Ticket{}, Forbiddenf("only a delegate agent token can file an autonomous ticket; a person creates one in Settings")
	}
	return readyAutonomous(draft, actor, now)
}

// NewInheritedAutonomousTicket returns an unsaved follow-up that an agent
// files while working an autonomous ticket, such as a repair for a broken
// build it hit. The owner's yes to run the parent without stopping covers the
// work it spawns, so the follow-up runs autonomously too, in the parent's repo.
// The caller checks the agent holds the parent's lease.
func NewInheritedAutonomousTicket(draft AutonomousDraft, parent Ticket, actor Actor, now time.Time) (Ticket, error) {
	if !actor.IsAgent() || !parent.IsAutonomous {
		return Ticket{}, Forbiddenf("only an agent working an autonomous ticket files an autonomous follow-up of it")
	}
	if draft.RepoID == 0 {
		draft.RepoID = parent.RepoID
	}
	if draft.RepoID != parent.RepoID {
		return Ticket{}, Invalidf("an autonomous follow-up stays in its parent's repo")
	}
	if draft.Account == "" {
		// A follow-up of a pinned ticket usually needs the same model.
		draft.Account = string(parent.Account)
	}
	return readyAutonomous(draft, actor, now)
}

func readyAutonomous(draft AutonomousDraft, actor Actor, now time.Time) (Ticket, error) {
	if draft.RepoID <= 0 {
		return Ticket{}, Invalidf("an autonomous ticket needs a repo_id")
	}
	ticket, err := NewTicket(draft.TicketDraft, actor, now)
	if err != nil {
		return Ticket{}, err
	}
	if err := ticket.reviseSpec(draft.Spec, now); err != nil {
		return Ticket{}, err
	}
	if ticket.Spec == "" {
		return Ticket{}, Invalidf("an autonomous ticket needs the agreed spec")
	}
	ticket.ApprovedSpecRevision = ticket.SpecRevision
	ticket.IsAutonomous = true
	ticket.Stage, ticket.Lane = StageReady, StageReady.Lane()
	return ticket, nil
}

// Gates returns the checkpoints that apply to the ticket, given its repo's.
// An autonomous ticket has none: the owner reviews its pull request.
func (t *Ticket) Gates(repo Gates) Gates {
	if t.IsAutonomous {
		return Gates{}
	}
	return repo
}

// IsLeased reports whether an agent currently holds the ticket.
func (t *Ticket) IsLeased(now time.Time) bool {
	return t.Lease.IsActive(now)
}

// IsBlocked reports whether an agent stopped and a person must decide.
func (t *Ticket) IsBlocked() bool {
	return t.BlockedReason != ""
}

// OwnerBlockPrefix starts the reason of a block on an autonomous ticket that
// only a person can resolve (hardware, money, access, closing a ticket).
const OwnerBlockPrefix = "Needs the owner:"

// IsOwnerBlock reports whether the ticket is blocked for a person.
func (t *Ticket) IsOwnerBlock() bool {
	return strings.HasPrefix(strings.TrimSpace(t.BlockedReason), OwnerBlockPrefix)
}

// NeedsOwner reports whether the ball is with the owner: questions to answer,
// a block to resolve, or a checkpoint or PR to review. An autonomous ticket
// asks the owner for nothing: its questions and blocks belong to the board
// manager, except a block the manager or a worker marked "Needs the owner:".
func (t *Ticket) NeedsOwner(openQuestions int) bool {
	if t.IsAutonomous {
		return t.IsOwnerBlock()
	}
	return openQuestions > 0 || t.IsBlocked() || t.Stage.IsOwnerReview()
}

// Owner says who acts next.
func (t *Ticket) Owner(openQuestions int) Owner {
	switch {
	case t.NeedsOwner(openQuestions):
		return OwnerHuman
	case t.Stage.IsAgentStage():
		return OwnerAgent
	case t.Stage.IsCompleted(), t.Stage == StageEpic:
		return OwnerNobody
	default:
		return OwnerAgent
	}
}

// IsClaimable reports whether an agent may take the ticket now: an agent stage,
// nothing waiting on the owner, and no live lease.
func (t *Ticket) IsClaimable(openQuestions int, now time.Time) bool {
	return t.Stage.IsAgentStage() && openQuestions == 0 && !t.IsBlocked() && !t.IsLeased(now)
}

// Reorder places the ticket at a new rank within its lane. Nothing else
// changes: reordering is never a way to move a ticket past a checkpoint.
func (t *Ticket) Reorder(rank float64, now time.Time) {
	t.Rank = rank
	t.UpdatedAt = now
}

// setStage is the only place a ticket's stage and lane change. Every stage
// change is a hand-off, so it always drops the lease.
func (t *Ticket) setStage(stage Stage, rank float64, now time.Time) bool {
	isLaneChange := t.Lane != stage.Lane()
	t.Stage, t.Lane, t.Rank = stage, stage.Lane(), rank
	t.Lease = nil
	t.WorkModel = ""
	t.UpdatedAt = now
	if isLaneChange {
		t.LaneChangedAt = now
		t.ArchivedAt = time.Time{}
	}
	return isLaneChange
}

// Claim gives the ticket to an agent until the lease expires.
func (t *Ticket) Claim(holder string, duration time.Duration, now time.Time) error {
	if t.IsLeased(now) && t.Lease.Holder != holder {
		return Conflictf("ticket %d is leased by %s", t.ID, t.Lease.Holder)
	}
	if !t.IsLeased(now) || t.Lease.Holder != holder {
		t.WorkModel = ""
	}
	t.Lease = &Lease{Holder: holder, ExpiresAt: now.Add(duration)}
	t.UpdatedAt = now
	return nil
}

// Release drops the lease so another agent may claim the ticket.
func (t *Ticket) Release(now time.Time) {
	t.Lease = nil
	// Preserve the queued Windows marker so disabling desktop work can skip
	// it without blocking the owner or repeatedly spending model calls.
	if t.Stage != StageBuild || !strings.HasSuffix(t.WorkModel, " · awaiting Windows") {
		t.WorkModel = ""
	}
	t.UpdatedAt = now
}

// Apply changes the given fields and returns the names of those that changed.
func (t *Ticket) Apply(edit TicketEdit, now time.Time) ([]string, error) {
	next := *t
	steps := []func(*Ticket, TicketEdit) (string, error){
		applyRepo, applyKind, applyTitle, applyBody, applyPRURL, applyBranch, applyAutonomous, applyAccount,
	}
	var changed []string
	for _, step := range steps {
		field, err := step(&next, edit)
		if err != nil {
			return nil, err
		}
		if field != "" {
			changed = append(changed, field)
		}
	}
	if len(changed) > 0 {
		next.UpdatedAt = now
		*t = next
	}
	return changed, nil
}

func applyRepo(t *Ticket, edit TicketEdit) (string, error) {
	if edit.RepoID == nil || *edit.RepoID == t.RepoID {
		return "", nil
	}
	if *edit.RepoID < 0 {
		return "", Invalidf("repo_id must be positive")
	}
	t.RepoID = *edit.RepoID
	t.HealthCheckMergeSequence = 0
	return "repo", nil
}

func applyAccount(t *Ticket, edit TicketEdit) (string, error) {
	if edit.Account == nil {
		return "", nil
	}
	account, err := ParseAccount(*edit.Account)
	if err != nil || account == t.Account {
		return "", err
	}
	t.Account = account
	return "account", nil
}

func applyKind(t *Ticket, edit TicketEdit) (string, error) {
	if edit.Kind == nil {
		return "", nil
	}
	kind, err := ParseKind(*edit.Kind)
	if err != nil || kind == t.Kind {
		return "", err
	}
	t.Kind = kind
	return "kind", nil
}

func applyTitle(t *Ticket, edit TicketEdit) (string, error) {
	if edit.Title == nil {
		return "", nil
	}
	title, err := RequireText("title", *edit.Title, MaxTitleLength)
	if err != nil || title == t.Title {
		return "", err
	}
	t.Title = title
	return "title", nil
}

func applyBody(t *Ticket, edit TicketEdit) (string, error) {
	if edit.Body == nil {
		return "", nil
	}
	body, err := LimitText("body", strings.TrimSpace(*edit.Body), MaxBodyLength)
	if err != nil || body == t.Body {
		return "", err
	}
	t.Body = body
	return "body", nil
}

func applyPRURL(t *Ticket, edit TicketEdit) (string, error) {
	if edit.PRURL == nil {
		return "", nil
	}
	prURL, err := parseOptionalURL("pr_url", *edit.PRURL)
	if err != nil || prURL == t.PRURL {
		return "", err
	}
	t.PRURL = prURL
	return "pr_url", nil
}

func applyBranch(t *Ticket, edit TicketEdit) (string, error) {
	if edit.Branch == nil {
		return "", nil
	}
	branch, err := LimitText("branch", strings.TrimSpace(*edit.Branch), MaxBranchLength)
	if err != nil || branch == t.Branch {
		return "", err
	}
	t.Branch = branch
	return "branch", nil
}

func applyAutonomous(t *Ticket, edit TicketEdit) (string, error) {
	if edit.IsAutonomous == nil || *edit.IsAutonomous == t.IsAutonomous {
		return "", nil
	}
	if *edit.IsAutonomous && !t.Stage.MayTurnAutonomous() {
		return "", Conflictf("ticket %d can run autonomously once its spec is past review and it is not waiting at a checkpoint (stage ready, design or build)", t.ID)
	}
	t.IsAutonomous = *edit.IsAutonomous
	return "autonomous", nil
}

// urlCharacters is the RFC 3986 unreserved, reserved and percent characters.
var urlCharacters = regexp.MustCompile(`^[A-Za-z0-9\-._~:/?#\[\]@!$&'()*+,;=%]+$`)

// parseOptionalURL accepts empty or an absolute http(s) URL, so a link stored
// on a ticket can never become a javascript: href in the UI.
func parseOptionalURL(field, raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", nil
	}
	if _, err := LimitText(field, value, MaxURLLength); err != nil {
		return "", err
	}
	// Only characters RFC 3986 allows: no spaces, angle brackets, quotes or
	// backticks, which could break out of where a URL is shown.
	if !urlCharacters.MatchString(value) {
		return "", Invalidf("%s contains characters a URL may not contain; percent-encode them", field)
	}
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil {
		return "", Invalidf("%s must be an absolute http or https URL without a user name or password", field)
	}
	return value, nil
}

// NewBoardFiledAutonomousTicket returns an unsaved autonomous ticket the board
// files on its own, such as the fix for a test it quarantined. The owner's
// standing approval of that mechanism stands in for a delegate's agreed spec.
func NewBoardFiledAutonomousTicket(draft AutonomousDraft, now time.Time) (Ticket, error) {
	return readyAutonomous(draft, SystemActor, now)
}
