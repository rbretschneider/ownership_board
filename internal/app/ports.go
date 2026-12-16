package app

import (
	"context"
	"time"

	"github.com/rbretschneider/ownership_board/internal/clock"
	"github.com/rbretschneider/ownership_board/internal/domain"
)

// Store runs units of work against persistence. Write wraps fn in a
// transaction that commits only when fn returns nil.
type Store interface {
	Read(ctx context.Context, fn func(Repos) error) error
	Write(ctx context.Context, fn func(Repos) error) error
}

// Repos is the set of repositories bound to one unit of work. ("Repository"
// here is the persistence pattern; code repositories are Repo.)
type Repos interface {
	BuildJobs() BuildJobRepository
	BuildBatches() BuildBatchRepository
	TestQuarantine() TestQuarantineRepository
	Verdicts() VerdictRepository
	RunnerNames() RunnerNameRepository
	ManagerUsage() ManagerUsageRepository
	BuildHostEvents() BuildHostEventRepository
	BuildHosts() BuildHostRepository
	BuildHostPairingCodes() BuildHostPairingCodeRepository
	Tickets() TicketRepository
	Questions() QuestionRepository
	Timeline() TimelineRepository
	CodeRepos() RepoRepository
	SourceStatuses() SourceStatusRepository
	WorkLinks() WorkLinkRepository
	Decisions() DecisionRepository
	Relations() RelationRepository
	Settings() SettingsRepository
	Usage() UsageRepository
}

// UsageRepository persists the token usage reported for tickets.
type UsageRepository interface {
	// Record stores a report; false when its call key was already recorded.
	Record(ctx context.Context, report domain.UsageReport) (bool, error)
	ForTicket(ctx context.Context, ticketID int64) (domain.TokenUsage, error)
	// Totals maps each ticket with reported usage to its sum.
	Totals(ctx context.Context) (map[int64]domain.TokenUsage, error)
}

// TicketFilter narrows a ticket listing. The zero value matches every ticket.
type TicketFilter struct {
	// IsScoped limits results to RepoIDs, plus tickets without a repo when
	// IncludeUnassigned is set.
	IsScoped          bool
	RepoIDs           []int64
	IncludeUnassigned bool
	// ExcludeAutonomous leaves out autonomous stories, whatever the scope.
	// Autonomous bugs stay: they repair main, which the stories in flight
	// usually need before they can merge.
	ExcludeAutonomous bool
	// AutonomousFullRepoIDs leaves out the autonomous stories of these repos
	// (0 for tickets without a repo): each is at its in-flight limit. Bugs and
	// pipeline stories stay, as with ExcludeAutonomous.
	AutonomousFullRepoIDs []int64
	ExcludeWindowsWaiting bool
	// ExcludeBuildingOnHost leaves out tickets whose build-host job is still
	// queued or running: the worker released them to take other work, and the
	// ticket is claimable again once the job reports.
	ExcludeBuildingOnHost bool
	// ExcludeIDs leaves out these tickets, such as builds held back for
	// sharing files with a build already under way.
	ExcludeIDs []int64
	// ExcludeArchived leaves out tickets someone archived, and tickets deployed
	// at or before DeployedCutoff.
	ExcludeArchived bool
	DeployedCutoff  time.Time
	// FilterAccount limits results to tickets open to Account: unpinned ones,
	// plus those pinned to Account when it names one.
	FilterAccount bool
	Account       domain.Account
}

// TicketRepository persists tickets.
type TicketRepository interface {
	MergedSinceHealthCheck(ctx context.Context, repoID, afterSequence int64) ([]domain.Ticket, error)
	HasOpenHealthCheck(ctx context.Context, repoID int64) (bool, error)
	Get(ctx context.Context, id int64) (domain.Ticket, error)
	List(ctx context.Context, filter TicketFilter) ([]domain.Ticket, error)
	Insert(ctx context.Context, ticket *domain.Ticket) error
	Update(ctx context.Context, ticket domain.Ticket) error
	Delete(ctx context.Context, id int64) error
	// LaneOrder returns ticket ids and ranks in a lane, sorted by rank.
	LaneOrder(ctx context.Context, lane domain.Lane) ([]RankedTicket, error)
	SetRank(ctx context.Context, id int64, rank float64) error
	// NextClaimable returns the top claimable ticket in stage matching filter:
	// unleased, not blocked, with no open questions, and with every ticket it
	// depends on completed.
	NextClaimable(ctx context.Context, stage domain.Stage, filter TicketFilter, now time.Time) (domain.Ticket, bool, error)
	// CountInFlightAutonomous counts autonomous tickets in design or build,
	// in any repo, whether leased, blocked or waiting.
	CountInFlightAutonomous(ctx context.Context) (int, error)
	// InFlightAutonomousByRepo counts the same tickets per repo (0 for
	// tickets without one).
	InFlightAutonomousByRepo(ctx context.Context) (map[int64]int, error)
	// LeasedByRepo counts tickets a worker holds a live lease on, per repo.
	LeasedByRepo(ctx context.Context, now time.Time) (map[int64]int, error)
	// CountAutonomousFiledSince counts autonomous tickets createdBy filed
	// after since.
	CountAutonomousFiledSince(ctx context.Context, createdBy string, since time.Time) (int, error)
}

// SettingsRepository persists the board-wide settings.
type SettingsRepository interface {
	// Get returns the stored settings; a missing or unreadable value gives
	// that setting's default.
	Get(ctx context.Context) (domain.BoardSettings, error)
	Save(ctx context.Context, settings domain.BoardSettings, actor domain.Actor, now time.Time) error
}

// RankedTicket is a ticket's position within its lane.
type RankedTicket struct {
	ID   int64
	Rank float64
}

// QuestionRepository persists question rounds.
type QuestionRepository interface {
	ForTicket(ctx context.Context, ticketID int64) ([]domain.Question, error)
	Insert(ctx context.Context, question *domain.Question) error
	SaveAnswer(ctx context.Context, question domain.Question) error
	// OpenCounts maps ticket id to its number of unanswered questions.
	OpenCounts(ctx context.Context) (map[int64]int, error)
	LatestRound(ctx context.Context, ticketID int64) (int, error)
}

// TimelineRepository persists ticket history.
type TimelineRepository interface {
	Append(ctx context.Context, entry *domain.TimelineEntry) error
	ForTicket(ctx context.Context, ticketID int64) ([]domain.TimelineEntry, error)
	// OfTypes returns every entry of the given types, ordered by ticket and
	// then by when it was recorded.
	OfTypes(ctx context.Context, types []domain.TimelineType) ([]domain.TimelineEntry, error)
	// StageSignals returns every stage move, work-model report and agent
	// "Windows verification queued" comment, ordered by ticket and then by
	// when it was recorded; enough to count stage attempts.
	StageSignals(ctx context.Context) ([]domain.TimelineEntry, error)
}

// RepoRepository persists code repos.
type RepoRepository interface {
	List(ctx context.Context) ([]domain.Repo, error)
	Get(ctx context.Context, id int64) (domain.Repo, error)
	// ByFullName returns every repo with that name; mirrors on two providers
	// share one.
	ByFullName(ctx context.Context, fullName string) ([]domain.Repo, error)
	ByProvider(ctx context.Context, provider domain.Provider) ([]domain.Repo, error)
	Insert(ctx context.Context, repo *domain.Repo) error
	// Update writes everything but the checkpoint settings.
	Update(ctx context.Context, repo domain.Repo) error
	SetGates(ctx context.Context, repo domain.Repo) error
	// IsReferenced reports whether a ticket, work link or quarantine entry points at the repo.
	IsReferenced(ctx context.Context, id int64) (bool, error)
	// Rehome gives fromID onto's hosting identity and deletes onto's row.
	Rehome(ctx context.Context, fromID int64, onto domain.Repo) error
	// MergeInto moves from's tickets, work links and quarantined tests to onto,
	// carrying the health-check checkpoint of whichever side has merged history.
	// It refuses when both sides have merged tickets.
	MergeInto(ctx context.Context, from, onto domain.Repo) error
	SetBuildTargets(ctx context.Context, repo domain.Repo) error
	SetOverlapIgnore(ctx context.Context, repo domain.Repo) error
	// SetBatching writes the batched verification settings.
	SetBatching(ctx context.Context, repo domain.Repo) error
	// SetHealthCheck writes the health check interval.
	SetHealthCheck(ctx context.Context, repo domain.Repo) error
	// NextMergeSequence allocates the next repository-local completion position.
	NextMergeSequence(ctx context.Context, repoID int64) (int64, error)
	// RecordHealthCheck stores the last covered ticket and merge position together.
	RecordHealthCheck(ctx context.Context, repoID, throughTicket, throughSequence int64, at time.Time) error
}

// SourceStatusRepository persists the outcome of the last sync per provider.
type SourceStatusRepository interface {
	All(ctx context.Context) (map[domain.Provider]SyncOutcome, error)
	Save(ctx context.Context, provider domain.Provider, outcome SyncOutcome) error
}

// Clock supplies the current time so tests can control it.
type Clock = clock.Clock

// EventSink receives events after the change that produced them commits.
type EventSink interface {
	Publish(ctx context.Context, events []Event)
}

// Notifier pushes a message to the human.
type Notifier interface {
	Notify(ctx context.Context, notification Notification) error
}

// RepoSource lists the repos one hosting provider account can see.
type RepoSource interface {
	Provider() domain.Provider
	// Label names the source for people, such as "Forgejo (git.example.com)".
	Label() string
	IsConfigured() bool
	List(ctx context.Context) ([]domain.RepoListing, error)
}

// ManagerUsageRepository keeps the board manager's spend per UTC day.
type ManagerUsageRepository interface {
	Add(ctx context.Context, day string, sessions int, costUSD float64, now time.Time) error
	Day(ctx context.Context, day string) (domain.ManagerUsage, error)
	AddSession(ctx context.Context, session domain.ManagerSession) error
	RecentSessions(ctx context.Context, limit int) ([]domain.ManagerSession, error)
}
