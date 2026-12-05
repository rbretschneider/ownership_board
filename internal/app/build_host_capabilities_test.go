package app_test

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"log/slog"
	"strings"
	"testing"

	"github.com/rbretschneider/ownership_board/internal/app"
	"github.com/rbretschneider/ownership_board/internal/domain"
)

// 2026-12-02: a second Windows host without a GPU was about to join, and
// makercad's GL jobs required no tag. The owner's delegate retags hosts, with a
// reason that is logged; plain workers and the board manager cannot.
func TestDelegateRetagsABuildHostByName(t *testing.T) {
	f := newFixture(t)
	f.store.SQL().Exec(`INSERT INTO users(id,name,email,created_at) VALUES(1,'Owner','o@example.com','2026-01-01T00:00:00.000Z')`)
	var logs bytes.Buffer
	s := app.NewBuildHostService(f.store, f.clock, slog.New(slog.NewTextHandler(&logs, nil)), nil)
	code, err := s.CreatePairingCode(f.ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	key := ed25519.NewKeyFromSeed(make([]byte, 32))
	if _, err := s.Pair(f.ctx, app.BuildHostPairInput{Code: code.Code.Reveal(), Name: "idaho", PublicKey: base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)), Facts: []byte(machineFacts)}); err != nil {
		t.Fatal(err)
	}
	reason := "makercad's verification needs real OpenGL"
	for _, actor := range []domain.Actor{agent, manager} {
		if _, err := s.SetCapabilities(f.ctx, actor, "idaho", []string{"gl"}, reason); domain.KindOf(err) != domain.KindForbidden {
			t.Fatalf("%s retagged a host: %v", actor.Name, err)
		}
	}
	if _, err := s.SetCapabilities(f.ctx, delegate, "idaho", []string{"gl"}, " "); domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("a delegate retagged without a reason: %v", err)
	}
	if _, err := s.SetCapabilities(f.ctx, delegate, "maine-win", []string{"gl"}, reason); domain.KindOf(err) != domain.KindNotFound || !strings.Contains(err.Error(), "idaho") {
		t.Fatalf("an unknown host should name the known ones: %v", err)
	}
	host, err := s.SetCapabilities(f.ctx, delegate, "IDAHO", []string{"python", "gl", "dotnet", "gl"}, reason)
	if err != nil || strings.Join(host.Capabilities, ",") != "dotnet,gl,python" {
		t.Fatalf("retag: %v %v", host.Capabilities, err)
	}
	if !strings.Contains(logs.String(), "build_host.capabilities_set") || !strings.Contains(logs.String(), reason) {
		t.Fatalf("the change and its reason are not logged: %s", logs.String())
	}
	stored, err := s.Get(f.ctx, owner, host.ID)
	if err != nil || strings.Join(stored.Capabilities, ",") != "dotnet,gl,python" || stored.Name != "idaho" {
		t.Fatalf("stored host: %+v %v", stored, err)
	}
	if _, err := s.SetCapabilities(f.ctx, delegate, "idaho", []string{"bad tag!"}, reason); domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("an invalid tag was accepted: %v", err)
	}
}

// 2026-12-05: idaho never went idle long enough for its agent upgrade, and only
// the web UI could stop it claiming. The owner's delegate pauses and resumes a
// host by name, with a reason that is logged; workers and the manager cannot.
func TestDelegatePausesAndResumesABuildHost(t *testing.T) {
	f := newFixture(t)
	f.store.SQL().Exec(`INSERT INTO users(id,name,email,created_at) VALUES(1,'Owner','o@example.com','2026-01-01T00:00:00.000Z')`)
	var logs bytes.Buffer
	s := app.NewBuildHostService(f.store, f.clock, slog.New(slog.NewTextHandler(&logs, nil)), nil)
	code, err := s.CreatePairingCode(f.ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	key := ed25519.NewKeyFromSeed(make([]byte, 32))
	if _, err := s.Pair(f.ctx, app.BuildHostPairInput{Code: code.Code.Reveal(), Name: "idaho", PublicKey: base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)), Facts: []byte(machineFacts)}); err != nil {
		t.Fatal(err)
	}
	reason := "drain idaho for its agent 1.3 upgrade"
	for _, actor := range []domain.Actor{agent, manager} {
		if _, err := s.SetPaused(f.ctx, actor, "idaho", true, reason); domain.KindOf(err) != domain.KindForbidden {
			t.Fatalf("%s paused a host: %v", actor.Name, err)
		}
	}
	if _, err := s.SetPaused(f.ctx, delegate, "idaho", true, " "); domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("a delegate paused without a reason: %v", err)
	}
	if _, err := s.SetPaused(f.ctx, delegate, "maine-win", true, reason); domain.KindOf(err) != domain.KindNotFound || !strings.Contains(err.Error(), "idaho") {
		t.Fatalf("an unknown host should name the known ones: %v", err)
	}
	host, err := s.SetPaused(f.ctx, delegate, "IDAHO", true, reason)
	if err != nil || host.Enabled {
		t.Fatalf("pause: %+v %v", host, err)
	}
	if stored, err := s.Get(f.ctx, owner, host.ID); err != nil || stored.Enabled {
		t.Fatalf("stored host after pause: %+v %v", stored, err)
	}
	if !strings.Contains(logs.String(), "build_host.paused") || !strings.Contains(logs.String(), reason) || !strings.Contains(logs.String(), delegate.Name) {
		t.Fatalf("the pause, its reason and who did it are not logged: %s", logs.String())
	}
	logs.Reset()
	if _, err := s.SetPaused(f.ctx, delegate, "idaho", true, reason); err != nil || logs.Len() != 0 {
		t.Fatalf("pausing a paused host should change and log nothing: %v %s", err, logs.String())
	}
	back := "agent 1.3 installed"
	host, err = s.SetPaused(f.ctx, delegate, "idaho", false, back)
	if err != nil || !host.Enabled {
		t.Fatalf("resume: %+v %v", host, err)
	}
	if !strings.Contains(logs.String(), "build_host.resumed") || !strings.Contains(logs.String(), back) {
		t.Fatalf("the resume and its reason are not logged: %s", logs.String())
	}
	if _, err := s.Revoke(f.ctx, owner, host.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetPaused(f.ctx, delegate, "idaho", false, back); domain.KindOf(err) != domain.KindConflict {
		t.Fatalf("a revoked host was resumed: %v", err)
	}
}

func TestDelegateSetsARepoBuildTargets(t *testing.T) {
	f := newFixture(t, &scriptedSource{names: []string{"example/app"}})
	if err := f.repos.Sync(f.ctx); err != nil {
		t.Fatal(err)
	}
	repo := f.repoNamed("example/app")
	targets := []domain.RepoBuildTarget{{OS: domain.BuildHostOS("windows"), Preset: "script", Capabilities: []string{"gl"}}}
	reason := "GL tests need a host with a GPU"
	for _, actor := range []domain.Actor{agent, manager} {
		if _, err := f.repos.SetBuildTargets(f.ctx, actor, repo.ID, targets, reason); domain.KindOf(err) != domain.KindForbidden {
			t.Fatalf("%s set build targets: %v", actor.Name, err)
		}
	}
	if _, err := f.repos.SetBuildTargets(f.ctx, delegate, repo.ID, targets, ""); domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("a delegate set targets without a reason: %v", err)
	}
	if _, err := f.repos.SetBuildTargets(f.ctx, delegate, repo.ID, []domain.RepoBuildTarget{{OS: "windows", Preset: "make", Capabilities: []string{}}}, reason); domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("an invalid preset was accepted: %v", err)
	}
	saved, err := f.repos.SetBuildTargets(f.ctx, delegate, repo.ID, targets, reason)
	if err != nil || len(saved.BuildTargets) != 1 || saved.BuildTargets[0].Capabilities[0] != "gl" {
		t.Fatalf("set: %+v %v", saved.BuildTargets, err)
	}
	if got := f.repoNamed("example/app"); len(got.BuildTargets) != 1 || got.BuildTargets[0].Preset != "script" {
		t.Fatalf("stored targets: %+v", got.BuildTargets)
	}
}
