package app_test

import (
	"context"
	"testing"

	"github.com/rbretschneider/ownership_board/internal/domain"
)

// scriptedSource lists whatever repos it currently holds.
type scriptedSource struct {
	names []string
}

func (s *scriptedSource) Provider() domain.Provider { return domain.ProviderForgejo }
func (s *scriptedSource) Label() string             { return "Forgejo" }
func (s *scriptedSource) IsConfigured() bool        { return true }

func (s *scriptedSource) List(context.Context) ([]domain.RepoListing, error) {
	listings := make([]domain.RepoListing, 0, len(s.names))
	for _, name := range s.names {
		listings = append(listings, domain.RepoListing{Provider: domain.ProviderForgejo, FullName: name})
	}
	return listings, nil
}

func (f *fixture) repoNamed(name string) domain.Repo {
	f.t.Helper()
	repos, err := f.repos.List(f.ctx)
	if err != nil {
		f.t.Fatalf("list repos: %v", err)
	}
	for _, repo := range repos {
		if repo.FullName == name {
			return repo
		}
	}
	f.t.Fatalf("repo %s is not on the board", name)
	return domain.Repo{}
}

func TestRepoDroppedByProviderIsKeptAndMarkedMissing(t *testing.T) {
	source := &scriptedSource{names: []string{"me/kept", "me/dropped"}}
	f := newFixture(t, source)
	if err := f.repos.Sync(f.ctx); err != nil {
		t.Fatalf("first sync: %v", err)
	}
	source.names = []string{"me/kept"}
	if err := f.repos.Sync(f.ctx); err != nil {
		t.Fatalf("second sync: %v", err)
	}
	if !f.repoNamed("me/dropped").IsMissing() || f.repoNamed("me/kept").IsMissing() {
		t.Fatal("missing flags are wrong after the repo dropped out")
	}
	source.names = []string{"me/kept", "me/dropped"}
	if err := f.repos.Sync(f.ctx); err != nil {
		t.Fatalf("third sync: %v", err)
	}
	if f.repoNamed("me/dropped").IsMissing() {
		t.Fatal("a repo that came back is still marked missing")
	}
}

func TestOneInvalidListingDoesNotBlockTheRest(t *testing.T) {
	source := &scriptedSource{names: []string{"not a valid name", "me/fine"}}
	f := newFixture(t, source)
	if err := f.repos.Sync(f.ctx); err != nil {
		t.Fatalf("sync: %v", err)
	}
	f.repoNamed("me/fine")
}

func TestRepoSyncLeavesCheckpointsAlone(t *testing.T) {
	source := &scriptedSource{names: []string{"me/app"}}
	f := newFixture(t, source)
	if err := f.repos.Sync(f.ctx); err != nil {
		t.Fatalf("first sync: %v", err)
	}
	on, off := true, false
	repo := f.repoNamed("me/app")
	if _, err := f.repos.Restyle(f.ctx, owner, repo.ID, domain.RepoStyle{RequireSpecApproval: &off, RequireDesignApproval: &on}); err != nil {
		t.Fatalf("Restyle: %v", err)
	}
	if err := f.repos.Sync(f.ctx); err != nil {
		t.Fatalf("second sync: %v", err)
	}
	if got := f.repoNamed("me/app"); got.RequireSpecApproval || !got.RequireDesignApproval {
		t.Fatalf("sync changed the checkpoints: spec %v design %v", got.RequireSpecApproval, got.RequireDesignApproval)
	}
}

func TestOnlyPeopleChangeTheHealthCheckInterval(t *testing.T) {
	source := &scriptedSource{names: []string{"me/app"}}
	f := newFixture(t, source)
	if err := f.repos.Sync(f.ctx); err != nil {
		t.Fatalf("sync: %v", err)
	}
	repo := f.repoNamed("me/app")
	if repo.HealthCheckEvery != 8 {
		t.Fatalf("default interval %d, want 8", repo.HealthCheckEvery)
	}
	every := 12
	if _, err := f.repos.Restyle(f.ctx, agent, repo.ID, domain.RepoStyle{HealthCheckEvery: &every}); domain.KindOf(err) != domain.KindForbidden {
		t.Fatalf("agent restyle error: %v", err)
	}
	if got := f.repoNamed("me/app"); got.HealthCheckEvery != 8 {
		t.Fatalf("agent changed the interval to %d", got.HealthCheckEvery)
	}
	if _, err := f.repos.Restyle(f.ctx, owner, repo.ID, domain.RepoStyle{HealthCheckEvery: &every}); err != nil {
		t.Fatalf("owner restyle: %v", err)
	}
	if err := f.repos.Sync(f.ctx); err != nil {
		t.Fatalf("second sync: %v", err)
	}
	if got := f.repoNamed("me/app"); got.HealthCheckEvery != 12 {
		t.Fatalf("interval %d after owner change and sync, want 12", got.HealthCheckEvery)
	}
}

func TestRepoBuildTargetsSurviveProviderChanges(t *testing.T) {
	source := &scriptedSource{names: []string{"example/app"}}
	f := newFixture(t, source)
	if err := f.repos.Sync(f.ctx); err != nil {
		t.Fatal(err)
	}
	repo := f.repoNamed("example/app")
	targets := []domain.RepoBuildTarget{{OS: "linux", Preset: "cmake"}}
	if _, err := f.repos.Restyle(f.ctx, agent, repo.ID, domain.RepoStyle{BuildTargets: &targets}); err == nil {
		t.Fatal("agent edit")
	}
	if _, err := f.repos.Restyle(f.ctx, owner, repo.ID, domain.RepoStyle{BuildTargets: &targets}); err != nil {
		t.Fatal(err)
	}
	for _, names := range [][]string{{"example/app"}, {}, {"example/app"}} {
		source.names = names
		if err := f.repos.Sync(f.ctx); err != nil {
			t.Fatal(err)
		}
		if got := f.repoNamed("example/app"); len(got.BuildTargets) != 1 || got.BuildTargets[0].Preset != "cmake" {
			t.Fatal(got)
		}
	}
	empty := []domain.RepoBuildTarget{}
	got, err := f.repos.Restyle(f.ctx, owner, repo.ID, domain.RepoStyle{BuildTargets: &empty})
	if err != nil || len(got.BuildTargets) != 0 {
		t.Fatal(got, err)
	}
}

func TestRepoBuildTargetsCombinedEditRollback(t *testing.T) {
	f := newFixture(t)
	repo := f.repo("example/app")
	for _, trigger := range []string{
		`CREATE TRIGGER fail_repo_edit BEFORE UPDATE OF build_targets ON repos BEGIN SELECT RAISE(ABORT,'refused'); END`,
		`CREATE TRIGGER fail_repo_edit BEFORE UPDATE OF health_check_every ON repos BEGIN SELECT RAISE(ABORT,'refused'); END`,
	} {
		if _, err := f.store.SQL().Exec(trigger); err != nil {
			t.Fatal(err)
		}
		targets := []domain.RepoBuildTarget{{OS: "windows", Preset: "dotnet"}}
		description := "Changed"
		interval := 12
		if _, err := f.repos.Restyle(f.ctx, owner, repo.ID, domain.RepoStyle{BuildTargets: &targets, Description: &description, HealthCheckEvery: &interval}); err == nil {
			t.Fatal("expected failure")
		}
		got := f.repoNamed("example/app")
		if len(got.BuildTargets) != 0 || got.Description != repo.Description || got.HealthCheckEvery != repo.HealthCheckEvery {
			t.Fatal("partial edit", got)
		}
		if _, err := f.store.SQL().Exec(`DROP TRIGGER fail_repo_edit`); err != nil {
			t.Fatal(err)
		}
	}
}

// 2026-11-29: #305 waited 36 h behind a looping #302 on one shared test file.
// The board manager and delegate agents can add a pattern, with a reason; a
// plain worker cannot, and only people rewrite or shrink the list.
func TestDelegatesAndTheManagerCanAddAnOverlapIgnorePattern(t *testing.T) {
	f := newFixture(t, &scriptedSource{names: []string{"example/app"}})
	if err := f.repos.Sync(f.ctx); err != nil {
		t.Fatal(err)
	}
	repo := f.repoNamed("example/app")
	reason := "stories only append test cases to this file"
	if _, _, err := f.repos.IgnoreOverlap(f.ctx, agent, repo.ID, "tests/ui/DressUpWorkflowTests.cpp", reason); domain.KindOf(err) != domain.KindForbidden {
		t.Fatalf("a plain worker added a pattern: %v", err)
	}
	if _, _, err := f.repos.IgnoreOverlap(f.ctx, manager, repo.ID, "tests/ui/DressUpWorkflowTests.cpp", "  "); domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("an agent added a pattern without a reason: %v", err)
	}
	if _, _, err := f.repos.IgnoreOverlap(f.ctx, manager, repo.ID, "../outside.cpp", reason); domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("an invalid pattern was accepted: %v", err)
	}
	saved, added, err := f.repos.IgnoreOverlap(f.ctx, manager, repo.ID, " tests/ui/DressUpWorkflowTests.cpp ", reason)
	if err != nil || !added || len(saved.OverlapIgnore) != 1 || saved.OverlapIgnore[0] != "tests/ui/DressUpWorkflowTests.cpp" {
		t.Fatalf("manager add: %v %v %v", saved.OverlapIgnore, added, err)
	}
	if _, added, err := f.repos.IgnoreOverlap(f.ctx, delegate, repo.ID, "tests/ui/DressUpWorkflowTests.cpp", reason); err != nil || added {
		t.Fatalf("a repeat add should be a no-op: added=%v err=%v", added, err)
	}
	saved, added, err = f.repos.IgnoreOverlap(f.ctx, delegate, repo.ID, "src/ui/src/*Registry.cpp", reason)
	if err != nil || !added || len(saved.OverlapIgnore) != 2 {
		t.Fatalf("delegate add: %v %v %v", saved.OverlapIgnore, added, err)
	}
	if got := f.repoNamed("example/app"); len(got.OverlapIgnore) != 2 || got.OverlapIgnore[0] != "tests/ui/DressUpWorkflowTests.cpp" {
		t.Fatalf("stored list: %v", got.OverlapIgnore)
	}
	if _, added, err := f.repos.IgnoreOverlap(f.ctx, owner, repo.ID, "docs/shared.md", ""); err != nil || !added {
		t.Fatalf("a person needs no reason: added=%v err=%v", added, err)
	}
}

func TestRepoOverlapIgnoreEditsAndSync(t *testing.T) {
	source := &scriptedSource{names: []string{"example/app"}}
	f := newFixture(t, source)
	if err := f.repos.Sync(f.ctx); err != nil {
		t.Fatal(err)
	}
	repo := f.repoNamed("example/app")
	patterns := []string{" src/*/Catalog.cpp "}
	every := 3
	style := domain.RepoStyle{OverlapIgnore: &patterns, HealthCheckEvery: &every}
	if _, err := f.repos.Restyle(f.ctx, agent, repo.ID, style); domain.KindOf(err) != domain.KindForbidden {
		t.Fatal(err)
	}
	saved, err := f.repos.Restyle(f.ctx, owner, repo.ID, style)
	if err != nil || saved.OverlapIgnore[0] != "src/*/Catalog.cpp" || saved.HealthCheckEvery != 3 {
		t.Fatal(saved, err)
	}
	for _, names := range [][]string{{"example/app"}, {}, {"example/app"}} {
		source.names = names
		if err := f.repos.Sync(f.ctx); err != nil {
			t.Fatal(err)
		}
		if got := f.repoNamed("example/app"); len(got.OverlapIgnore) != 1 || got.OverlapIgnore[0] != "src/*/Catalog.cpp" {
			t.Fatal(got)
		}
	}
	bad := []string{"../file.go"}
	description := "changed"
	every = 4
	if _, err := f.repos.Restyle(f.ctx, owner, repo.ID, domain.RepoStyle{Description: &description, OverlapIgnore: &bad, HealthCheckEvery: &every}); err == nil {
		t.Fatal("invalid update accepted")
	}
	if got := f.repoNamed("example/app"); got.Description == description || got.HealthCheckEvery != 3 || len(got.OverlapIgnore) != 1 {
		t.Fatal(got)
	}
	patterns = []string{}
	saved, err = f.repos.Restyle(f.ctx, owner, repo.ID, domain.RepoStyle{OverlapIgnore: &patterns})
	if err != nil || saved.OverlapIgnore == nil || len(saved.OverlapIgnore) != 0 {
		t.Fatal(saved, err)
	}
}

func TestARepoMovesToAnotherHostWithItsTicketsAndSettings(t *testing.T) {
	source := &scriptedSource{names: []string{"example/app"}}
	f := newFixture(t, source)
	old := f.repo("example/app")
	targets := []domain.RepoBuildTarget{{OS: "windows", Preset: "cmake", Capabilities: []string{"gl"}}}
	if _, err := f.repos.Restyle(f.ctx, owner, old.ID, domain.RepoStyle{BuildTargets: &targets}); err != nil {
		t.Fatal(err)
	}
	first := f.ticket("First", old.ID)
	second := f.ticket("Second", old.ID)
	if err := f.repos.Sync(f.ctx); err != nil {
		t.Fatal(err)
	}
	copy := f.repoNamed("example/app")
	if copy.Provider != domain.ProviderForgejo || copy.ID == old.ID {
		t.Fatalf("want a separate Forgejo copy, got %+v", copy)
	}
	delegate := domain.Actor{Kind: domain.ActorAgent, ID: 3, Name: "chat", IsDelegate: true}
	manager := domain.Actor{Kind: domain.ActorAgent, ID: 4, Name: "manager", IsManager: true}
	for _, actor := range []domain.Actor{agent, manager} {
		if _, err := f.repos.Rehome(f.ctx, actor, old.ID, copy.ID, "move"); domain.KindOf(err) != domain.KindForbidden {
			t.Fatalf("%s: want forbidden, got %v", actor.Name, err)
		}
	}
	if _, err := f.repos.Rehome(f.ctx, delegate, old.ID, copy.ID, " "); domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("an agent must give a reason, got %v", err)
	}
	if _, err := f.repos.Rehome(f.ctx, owner, copy.ID, old.ID, ""); domain.KindOf(err) != domain.KindConflict {
		t.Fatalf("a repo with tickets cannot be taken over, got %v", err)
	}
	moved, err := f.repos.Rehome(f.ctx, delegate, old.ID, copy.ID, "MakerCAD moves to Forgejo")
	if err != nil {
		t.Fatal(err)
	}
	if moved.ID != old.ID || moved.Provider != domain.ProviderForgejo || moved.FullName != "example/app" || len(moved.BuildTargets) != 1 {
		t.Fatalf("moved repo %+v", moved)
	}
	if _, err := f.repos.Get(f.ctx, copy.ID); domain.KindOf(err) != domain.KindNotFound {
		t.Fatalf("the copy's row should be gone, got %v", err)
	}
	for _, id := range []int64{first, second} {
		if got := f.detail(id).Ticket.RepoID; got != old.ID {
			t.Fatalf("ticket %d repo %v", id, got)
		}
	}
	// The next sync refreshes the moved repo instead of adding another copy.
	if err := f.repos.Sync(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.repoNamed("example/app"); got.ID != old.ID {
		t.Fatalf("sync made a new copy %+v", got)
	}
}

func TestARepoMergesIntoACopyThatAlreadyHasTickets(t *testing.T) {
	source := &scriptedSource{names: []string{"example/app"}}
	f := newFixture(t, source)
	old := f.repo("example/app")
	first := f.ticket("First", old.ID)
	second := f.ticket("Second", old.ID)
	if err := f.repos.Sync(f.ctx); err != nil {
		t.Fatal(err)
	}
	copy := f.repoNamed("example/app")
	targets := []domain.RepoBuildTarget{{OS: "windows", Preset: "dotnet", Capabilities: []string{"winvm"}}}
	if _, err := f.repos.Restyle(f.ctx, owner, copy.ID, domain.RepoStyle{BuildTargets: &targets}); err != nil {
		t.Fatal(err)
	}
	third := f.ticket("Third", copy.ID)
	delegate := domain.Actor{Kind: domain.ActorAgent, ID: 3, Name: "chat", IsDelegate: true}
	merged, err := f.repos.Rehome(f.ctx, delegate, old.ID, copy.ID, "everything moves to Forgejo")
	if err != nil {
		t.Fatal(err)
	}
	if merged.ID != copy.ID || merged.Provider != domain.ProviderForgejo || len(merged.BuildTargets) != 1 || merged.BuildTargets[0].Preset != "dotnet" {
		t.Fatalf("merged repo %+v, want the copy with its own settings", merged)
	}
	for _, id := range []int64{first, second, third} {
		if got := f.detail(id).Ticket.RepoID; got != copy.ID {
			t.Fatalf("ticket %d repo %v, want %d", id, got, copy.ID)
		}
	}
	if _, err := f.repos.Get(f.ctx, old.ID); err != nil {
		t.Fatalf("the emptied repo stays on the board: %v", err)
	}
	// Moving back an empty repo onto a used one is still refused.
	if _, err := f.repos.Rehome(f.ctx, owner, old.ID, copy.ID, ""); domain.KindOf(err) != domain.KindConflict {
		t.Fatalf("an empty repo has nothing to merge, got %v", err)
	}
}
