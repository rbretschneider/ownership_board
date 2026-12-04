package app

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/rbretschneider/ownership_board/internal/domain"
)

// syncTimeout bounds one provider's listing so a hung API cannot stall a sync.
const syncTimeout = 60 * time.Second

// SourceCatalog returns the repo sources that are currently usable. It is
// asked again before every sync, so connecting or disconnecting a provider
// takes effect without a restart.
type SourceCatalog interface {
	Sources(ctx context.Context) ([]RepoSource, error)
}

// ProviderSummary is what the board knows about one provider's repos.
type ProviderSummary struct {
	RepoCount int
	LastSync  *SyncOutcome
}

// RepoService manages the repos tickets target and syncs them from hosting
// providers.
type RepoService struct {
	store   Store
	clock   Clock
	catalog SourceCatalog
	logger  *slog.Logger
}

// NewRepoService wires the service to its dependencies.
func NewRepoService(store Store, clock Clock, catalog SourceCatalog, logger *slog.Logger) *RepoService {
	return &RepoService{store: store, clock: clock, catalog: catalog, logger: logger}
}

// List returns every repo by full name.
func (s *RepoService) List(ctx context.Context) ([]domain.Repo, error) {
	var list []domain.Repo
	err := s.store.Read(ctx, func(repos Repos) error {
		var err error
		list, err = repos.CodeRepos().List(ctx)
		return err
	})
	return list, err
}

// Get returns one repo by id.
func (s *RepoService) Get(ctx context.Context, id int64) (domain.Repo, error) {
	var repo domain.Repo
	err := s.store.Read(ctx, func(repos Repos) error {
		var err error
		repo, err = repos.CodeRepos().Get(ctx, id)
		return err
	})
	return repo, err
}

// CreateManual adds a repo no provider lists.
func (s *RepoService) CreateManual(ctx context.Context, actor domain.Actor, draft domain.ManualRepoDraft) (domain.Repo, error) {
	if !actor.IsHuman() {
		return domain.Repo{}, domain.Forbiddenf("only a person can add repos")
	}
	repo, err := domain.NewManualRepo(draft, s.clock.Now())
	if err != nil {
		return domain.Repo{}, err
	}
	err = s.store.Write(ctx, func(repos Repos) error {
		return repos.CodeRepos().Insert(ctx, &repo)
	})
	return repo, err
}

// Rehome moves a repo to another host: the repo fromID takes over the hosting
// identity of ontoID (a repo the board synced from the new host, for example
// the Forgejo copy of a GitHub repo) and ontoID's row goes away. Every ticket,
// setting, build target and verdict stays on fromID, so a whole queue moves at
// once and dependencies between its tickets hold. A person or the owner's
// delegate agent may do it (an agent must say why), and only onto a different
// host's repo that nothing points at yet. (Ryan, 2026-11-30: MakerCAD moves
// from GitHub to Forgejo with 13 tickets in flight; moving them one by one
// breaks their dependency links.)
func (s *RepoService) Rehome(ctx context.Context, actor domain.Actor, fromID, ontoID int64, reason string) (domain.Repo, error) {
	if !actor.IsHuman() && !(actor.IsAgent() && actor.IsDelegate) {
		return domain.Repo{}, domain.Forbiddenf("only a person or the owner's delegate agent can move a repo to another host")
	}
	reason = strings.TrimSpace(reason)
	if actor.IsAgent() && reason == "" {
		return domain.Repo{}, domain.Invalidf("reason is required: say why the repo moves")
	}
	if len(reason) > maxOverlapIgnoreReason {
		return domain.Repo{}, domain.Invalidf("reason is at most %d bytes", maxOverlapIgnoreReason)
	}
	if fromID == ontoID {
		return domain.Repo{}, domain.Invalidf("a repo cannot move onto itself")
	}
	var moved domain.Repo
	err := s.store.Write(ctx, func(repos Repos) error {
		from, err := repos.CodeRepos().Get(ctx, fromID)
		if err != nil {
			return err
		}
		onto, err := repos.CodeRepos().Get(ctx, ontoID)
		if err != nil {
			return err
		}
		if from.Provider == onto.Provider {
			return domain.Invalidf("repo %d and repo %d are on the same host; move onto the new host's copy", fromID, ontoID)
		}
		referenced, err := repos.CodeRepos().IsReferenced(ctx, ontoID)
		if err != nil {
			return err
		}
		if referenced {
			moved, err = s.mergeInto(ctx, repos, from, onto)
			if err == nil {
				s.logger.Info("repo merged into its copy on another host", "from_repo_id", fromID, "onto_repo_id", ontoID,
					"from", string(from.Provider)+":"+from.FullName, "to", string(onto.Provider)+":"+onto.FullName,
					"by", actor.Name, "reason", reason)
			}
			return err
		}
		if err := repos.CodeRepos().Rehome(ctx, fromID, onto); err != nil {
			return err
		}
		moved, err = repos.CodeRepos().Get(ctx, fromID)
		if err == nil {
			s.logger.Info("repo moved to another host", "repo_id", fromID, "from", string(from.Provider)+":"+from.FullName,
				"to", string(onto.Provider)+":"+onto.FullName, "by", actor.Name, "reason", reason)
		}
		return err
	})
	return moved, err
}

// mergeInto moves every ticket, work link and quarantined test of from onto a
// copy of the same repo on another host that already has its own tickets, so
// it cannot be taken over. Both queues end up on onto, which keeps its own
// settings and build targets; dependencies hold because whole queues move.
// from stays on the board, empty. When only one side has merged history, its
// health-check checkpoint moves with it; when both do, their merge sequences
// would collide, so the merge is refused. (Ryan, 2026-12-04: "everything
// should be on forgejo"; mix3rr's GitHub copy kept four chained stories after
// the Forgejo copy had started its own.)
func (s *RepoService) mergeInto(ctx context.Context, repos Repos, from, onto domain.Repo) (domain.Repo, error) {
	if !strings.EqualFold(from.FullName, onto.FullName) {
		return domain.Repo{}, domain.Conflictf("repo %d already has tickets and is not a copy of %s; only a copy with the same name can absorb another", onto.ID, from.FullName)
	}
	used, err := repos.CodeRepos().IsReferenced(ctx, from.ID)
	if err != nil {
		return domain.Repo{}, err
	}
	if !used {
		return domain.Repo{}, domain.Conflictf("repo %d already has tickets and repo %d has none to move; only an unused copy can be taken over", onto.ID, from.ID)
	}
	if err := repos.CodeRepos().MergeInto(ctx, from, onto); err != nil {
		return domain.Repo{}, err
	}
	return repos.CodeRepos().Get(ctx, onto.ID)
}

// maxOverlapIgnoreReason bounds the reason given for ignoring a shared file.
const maxOverlapIgnoreReason = 500

// IgnoreOverlap adds one path pattern to a repo's overlap ignore list, so two
// builds that both touch the file no longer wait on each other to merge.
// People, delegate agents and the board manager may add a pattern; an agent
// must say why, and every change is logged. Only people remove patterns or
// rewrite the whole list (Restyle). (Ryan, 2026-11-29: #305 waited 36 h
// behind a looping #302 on one shared test file, and adding it to the list
// is a call the board manager should be able to make.)
func (s *RepoService) IgnoreOverlap(ctx context.Context, actor domain.Actor, repoID int64, pattern, reason string) (domain.Repo, bool, error) {
	if !actor.IsHuman() && !actor.MayFileAutonomous() {
		return domain.Repo{}, false, domain.Forbiddenf("only a person, a delegate agent or the board manager can add to a repo's overlap ignore list")
	}
	reason = strings.TrimSpace(reason)
	if actor.IsAgent() && reason == "" {
		return domain.Repo{}, false, domain.Invalidf("reason is required: say why builds touching this file need not wait on each other")
	}
	if len(reason) > maxOverlapIgnoreReason {
		return domain.Repo{}, false, domain.Invalidf("reason is at most %d bytes", maxOverlapIgnoreReason)
	}
	normalized, err := domain.NormalizeRepoOverlapIgnore([]string{pattern})
	if err != nil {
		return domain.Repo{}, false, err
	}
	var repo domain.Repo
	added := false
	err = s.store.Write(ctx, func(repos Repos) error {
		var err error
		if repo, err = repos.CodeRepos().Get(ctx, repoID); err != nil {
			return err
		}
		for _, existing := range repo.OverlapIgnore {
			if existing == normalized[0] {
				return nil
			}
		}
		next := append(append([]string{}, repo.OverlapIgnore...), normalized[0])
		if err := repo.Restyle(domain.RepoStyle{OverlapIgnore: &next}); err != nil {
			return err
		}
		added = true
		return repos.CodeRepos().SetOverlapIgnore(ctx, repo)
	})
	if err != nil {
		return domain.Repo{}, false, err
	}
	if added && s.logger != nil {
		s.logger.Info("overlap ignore pattern added", "repo", repo.FullName, "pattern", normalized[0], "actor", actor.Name, "reason", reason)
	}
	return repo, added, nil
}

// SetBuildTargets replaces a repo's build targets: the OS, preset and host
// capability tags its verification jobs require. A person or the owner's
// delegate agent may set them; the agent must say why, and the change is
// logged. Workers read them when they submit a job, so a tag the hosts lack
// leaves that repo's jobs queued: tag the hosts first. (Ryan, 2026-12-02.)
func (s *RepoService) SetBuildTargets(ctx context.Context, actor domain.Actor, repoID int64, targets []domain.RepoBuildTarget, reason string) (domain.Repo, error) {
	if !actor.IsHuman() && !(actor.IsAgent() && actor.IsDelegate) {
		return domain.Repo{}, domain.Forbiddenf("only a person or the owner's delegate agent can set a repo's build targets")
	}
	reason = strings.TrimSpace(reason)
	if actor.IsAgent() && reason == "" {
		return domain.Repo{}, domain.Invalidf("reason is required: say why the build targets change")
	}
	if len(reason) > maxOverlapIgnoreReason {
		return domain.Repo{}, domain.Invalidf("reason is at most %d bytes", maxOverlapIgnoreReason)
	}
	if targets == nil {
		targets = []domain.RepoBuildTarget{}
	}
	var repo domain.Repo
	err := s.store.Write(ctx, func(repos Repos) error {
		var err error
		if repo, err = repos.CodeRepos().Get(ctx, repoID); err != nil {
			return err
		}
		if err := repo.Restyle(domain.RepoStyle{BuildTargets: &targets}); err != nil {
			return err
		}
		return repos.CodeRepos().SetBuildTargets(ctx, repo)
	})
	if err != nil {
		return domain.Repo{}, err
	}
	if s.logger != nil {
		s.logger.Info("build targets set", "repo", repo.FullName, "targets", repo.BuildTargets, "actor", actor.Name, "reason", reason)
	}
	return repo, nil
}

// Restyle changes a repo's color, description, visibility override or
// checkpoints.
func (s *RepoService) Restyle(ctx context.Context, actor domain.Actor, id int64, style domain.RepoStyle) (domain.Repo, error) {
	if !actor.IsHuman() {
		return domain.Repo{}, domain.Forbiddenf("only a person can edit repos")
	}
	var repo domain.Repo
	err := s.store.Write(ctx, func(repos Repos) error {
		var err error
		if repo, err = repos.CodeRepos().Get(ctx, id); err != nil {
			return err
		}
		if err := repo.Restyle(style); err != nil {
			return err
		}
		if err := repos.CodeRepos().Update(ctx, repo); err != nil {
			return err
		}
		if style.ChangesGates() {
			if err := repos.CodeRepos().SetGates(ctx, repo); err != nil {
				return err
			}
		}
		if style.OverlapIgnore != nil {
			if err := repos.CodeRepos().SetOverlapIgnore(ctx, repo); err != nil {
				return err
			}
		}
		if style.BuildTargets != nil {
			if err := repos.CodeRepos().SetBuildTargets(ctx, repo); err != nil {
				return err
			}
		}
		if style.ChangesBatching() {
			if err := repos.CodeRepos().SetBatching(ctx, repo); err != nil {
				return err
			}
		}
		if style.ChangesHealthCheck() {
			return repos.CodeRepos().SetHealthCheck(ctx, repo)
		}
		return nil
	})
	if err == nil && style.ChangesHealthCheck() {
		s.logger.Info("repo health check interval changed", "repo", repo.FullName, "by", actor.Name,
			"health_check_every", repo.HealthCheckEvery)
	}
	if err == nil && style.ChangesBatching() {
		s.logger.Info("repo batched verification changed", "repo", repo.FullName, "by", actor.Name,
			"batch_verify", repo.BatchVerify, "batch_max", repo.BatchMax)
	}
	if err == nil && style.ChangesGates() {
		s.logger.Info("repo checkpoints changed", "repo", repo.FullName, "by", actor.Name,
			"require_spec_approval", repo.RequireSpecApproval, "require_design_approval", repo.RequireDesignApproval,
			"allow_agent_merge", repo.AllowAgentMerge, "deploy_mode", repo.DeployMode)
	}
	return repo, err
}

// Summaries reports repo counts and the last sync for every provider.
func (s *RepoService) Summaries(ctx context.Context) (map[domain.Provider]ProviderSummary, error) {
	summaries := map[domain.Provider]ProviderSummary{}
	err := s.store.Read(ctx, func(repos Repos) error {
		outcomes, err := repos.SourceStatuses().All(ctx)
		if err != nil {
			return err
		}
		all, err := repos.CodeRepos().List(ctx)
		for _, repo := range all {
			summary := summaries[repo.Provider]
			summary.RepoCount++
			summaries[repo.Provider] = summary
		}
		for provider, outcome := range outcomes {
			summary := summaries[provider]
			summary.LastSync = &outcome
			summaries[provider] = summary
		}
		return err
	})
	return summaries, err
}

// Sync refreshes repos from every usable provider. A failing provider is
// recorded on its status and does not stop the others. Repos a provider no
// longer lists are kept and marked missing, because tickets may still point
// at them.
func (s *RepoService) Sync(ctx context.Context) error {
	return s.syncWhere(ctx, func(domain.Provider) bool { return true })
}

// SyncProvider refreshes one provider's repos, for example right after it was
// connected.
func (s *RepoService) SyncProvider(ctx context.Context, provider domain.Provider) error {
	return s.syncWhere(ctx, func(candidate domain.Provider) bool { return candidate == provider })
}

func (s *RepoService) syncWhere(ctx context.Context, isWanted func(domain.Provider) bool) error {
	sources, err := s.catalog.Sources(ctx)
	if err != nil {
		return err
	}
	for _, source := range sources {
		if !source.IsConfigured() || !isWanted(source.Provider()) {
			continue
		}
		outcome := SyncOutcome{At: s.clock.Now()}
		if err := s.syncSource(ctx, source); err != nil {
			outcome.Error = err.Error()
			s.logger.Warn("repo sync failed", "provider", source.Provider(), "error", err)
		}
		if err := s.saveOutcome(ctx, source.Provider(), outcome); err != nil {
			return err
		}
	}
	return nil
}

// syncSource lists outside any transaction (it is network I/O), then writes.
func (s *RepoService) syncSource(ctx context.Context, source RepoSource) error {
	listCtx, cancel := context.WithTimeout(ctx, syncTimeout)
	defer cancel()
	listings, err := source.List(listCtx)
	if err != nil {
		return err
	}
	return s.store.Write(ctx, func(repos Repos) error {
		existing, err := repos.CodeRepos().ByProvider(ctx, source.Provider())
		if err != nil {
			return err
		}
		return s.upsert(ctx, repos.CodeRepos(), existing, listings)
	})
}

func (s *RepoService) upsert(ctx context.Context, store RepoRepository, existing []domain.Repo, listings []domain.RepoListing) error {
	byName := make(map[string]domain.Repo, len(existing))
	for _, repo := range existing {
		byName[repo.FullName] = repo
	}
	now := s.clock.Now()
	for _, listing := range listings {
		delete(byName, listing.FullName)
		err := s.upsertOne(ctx, store, existingRepo(existing, listing.FullName), listing, now)
		if domain.KindOf(err) == domain.KindInvalid {
			// Provider data is untrusted: one odd listing must not block the rest.
			s.logger.Warn("skipped an invalid repo listing", "provider", listing.Provider, "repo", listing.FullName, "error", err)
			continue
		}
		if err != nil {
			return fmt.Errorf("repo %s: %w", listing.FullName, err)
		}
	}
	return markMissing(ctx, store, byName, now)
}

func (s *RepoService) upsertOne(ctx context.Context, store RepoRepository, repo *domain.Repo, listing domain.RepoListing, now time.Time) error {
	if repo == nil {
		created, err := domain.NewSyncedRepo(listing, now)
		if err != nil {
			return err
		}
		return store.Insert(ctx, &created)
	}
	if err := repo.Refresh(listing, now); err != nil {
		return err
	}
	return store.Update(ctx, *repo)
}

func (s *RepoService) saveOutcome(ctx context.Context, provider domain.Provider, outcome SyncOutcome) error {
	return s.store.Write(ctx, func(repos Repos) error {
		return repos.SourceStatuses().Save(ctx, provider, outcome)
	})
}

func existingRepo(existing []domain.Repo, fullName string) *domain.Repo {
	for i := range existing {
		if existing[i].FullName == fullName {
			return &existing[i]
		}
	}
	return nil
}

// markMissing flags repos the provider did not list this time. They are kept,
// because tickets may still point at them.
func markMissing(ctx context.Context, store RepoRepository, unlisted map[string]domain.Repo, now time.Time) error {
	for _, repo := range unlisted {
		if repo.IsMissing() {
			continue
		}
		repo.MarkMissing(now)
		if err := store.Update(ctx, repo); err != nil {
			return fmt.Errorf("repo %s: %w", repo.FullName, err)
		}
	}
	return nil
}
