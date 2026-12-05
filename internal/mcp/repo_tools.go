package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/rbretschneider/ownership_board/internal/domain"
)

type ignoreOverlap struct{ s Services }

func (ignoreOverlap) Definition() Definition {
	return Definition{
		Name: "ignore_overlap",
		Description: "Add one file path or glob to a repo's overlap ignore list. Builds that both touch a listed file no longer wait for each other to merge. " +
			"Use it for files that many stories only append to without real conflicts, such as shared test files and registries, when a build is held behind another on that file. " +
			"Only a delegate or manager token (or a person) may call this, and an agent must give the reason. Removing patterns stays with the owner in repo settings.",
		InputSchema: object(map[string]any{
			"repo_id": prop("integer", "The repo (see list_repos)."),
			"pattern": prop("string", "A repo-relative path or glob, one segment per directory, for example `tests/ui/DressUpWorkflowTests.cpp` or `src/*/Catalog.cpp`."),
			"reason":  prop("string", "Why builds touching this file need not wait for each other, in a sentence."),
		}, "repo_id", "pattern", "reason"),
	}
}

func (t ignoreOverlap) Call(ctx context.Context, actor domain.Actor, raw json.RawMessage) (string, error) {
	var args struct {
		RepoID  int64  `json:"repo_id"`
		Pattern string `json:"pattern"`
		Reason  string `json:"reason"`
	}
	if err := decodeArguments(raw, &args); err != nil {
		return "", err
	}
	repo, added, err := t.s.Repos.IgnoreOverlap(ctx, actor, args.RepoID, args.Pattern, args.Reason)
	if err != nil {
		return "", err
	}
	if !added {
		return fmt.Sprintf("%s already ignores that pattern for overlap (%d patterns).", repo.FullName, len(repo.OverlapIgnore)), nil
	}
	return fmt.Sprintf("Added it to %s's overlap ignore list (%d patterns). Held builds that only shared this file can start on their next claim.", repo.FullName, len(repo.OverlapIgnore)), nil
}

type setBuildTargets struct{ s Services }

func (setBuildTargets) Definition() Definition {
	return Definition{
		Name: "set_build_targets",
		Description: "Replace a repo's build targets: for each, the build host OS, the preset (dotnet, cmake or script) and the capability tags a host must carry to run its verification jobs, " +
			"such as gl for a GPU or desktop and audio for interactive tests. Workers use them when they submit a job, so tag the hosts first (set_build_host_capabilities), " +
			"or the repo's jobs wait for a host that never comes. Delegate token (or a person) only, with a reason.",
		InputSchema: object(map[string]any{
			"repo_id": prop("integer", "The repo (see list_repos)."),
			"targets": map[string]any{
				"type":        "array",
				"description": "The full list; an empty list removes every target.",
				"items": object(map[string]any{
					"os":           prop("string", "windows, linux or macos."),
					"preset":       prop("string", "dotnet, cmake or script."),
					"capabilities": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Tags a host must carry, for example [\"gl\"]."},
				}, "os", "preset", "capabilities"),
			},
			"reason": prop("string", "Why the targets change, in a sentence."),
		}, "repo_id", "targets", "reason"),
	}
}

func (t setBuildTargets) Call(ctx context.Context, actor domain.Actor, raw json.RawMessage) (string, error) {
	var args struct {
		RepoID  int64                    `json:"repo_id"`
		Targets []domain.RepoBuildTarget `json:"targets"`
		Reason  string                   `json:"reason"`
	}
	if err := decodeArguments(raw, &args); err != nil {
		return "", err
	}
	repo, err := t.s.Repos.SetBuildTargets(ctx, actor, args.RepoID, args.Targets, args.Reason)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s build targets: %s.", repo.FullName, describeTargets(repo.BuildTargets)), nil
}

func describeTargets(targets []domain.RepoBuildTarget) string {
	if len(targets) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(targets))
	for _, target := range targets {
		parts = append(parts, fmt.Sprintf("%s / %s [%s]", target.OS, target.Preset, strings.Join(target.Capabilities, ", ")))
	}
	return strings.Join(parts, "; ")
}

type setBuildHostCapabilities struct{ s Services }

func (setBuildHostCapabilities) Definition() Definition {
	return Definition{
		Name: "set_build_host_capabilities",
		Description: "Replace a build host's capability tags, such as gl (a GPU with real OpenGL), desktop (an interactive session for UI tests) or audio (playback devices). " +
			"Jobs that require a tag run only on hosts that carry it. Nothing else about the host changes. Delegate token (or a person) only, with a reason.",
		InputSchema: object(map[string]any{
			"host":         prop("string", "The host's name, for example idaho."),
			"capabilities": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "The full tag list, for example [\"audio\", \"desktop\", \"dotnet\", \"gl\", \"python\"]."},
			"reason":       prop("string", "Why the tags change, in a sentence."),
		}, "host", "capabilities", "reason"),
	}
}

func (t setBuildHostCapabilities) Call(ctx context.Context, actor domain.Actor, raw json.RawMessage) (string, error) {
	var args struct {
		Host         string   `json:"host"`
		Capabilities []string `json:"capabilities"`
		Reason       string   `json:"reason"`
	}
	if err := decodeArguments(raw, &args); err != nil {
		return "", err
	}
	host, err := t.s.BuildHosts.SetCapabilities(ctx, actor, args.Host, args.Capabilities, args.Reason)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s now carries [%s].", host.Name, strings.Join(host.Capabilities, ", ")), nil
}

// pauseBuildHost and resumeBuildHost let the owner's delegate drain a build host
// (for an agent upgrade, a reboot or disk work) and put it back to work.
type pauseBuildHost struct{ s Services }

func (pauseBuildHost) Definition() Definition {
	return Definition{
		Name: "pause_build_host",
		Description: "Stop a build host from claiming new build jobs. The jobs it is running finish and report as usual, so the host drains; " +
			"use it before upgrading the host's agent, rebooting it or working on its disks, then resume_build_host. " +
			"Logged with who paused it and why. Delegate token (or a person) only, with a reason.",
		InputSchema: object(map[string]any{
			"host":   prop("string", "The host's name, for example idaho."),
			"reason": prop("string", "Why the host is paused, in a sentence."),
		}, "host", "reason"),
	}
}

func (t pauseBuildHost) Call(ctx context.Context, actor domain.Actor, raw json.RawMessage) (string, error) {
	return setBuildHostPaused(ctx, t.s, actor, raw, true)
}

type resumeBuildHost struct{ s Services }

func (resumeBuildHost) Definition() Definition {
	return Definition{
		Name:        "resume_build_host",
		Description: "Let a paused build host claim build jobs again. Logged with who resumed it and why. Delegate token (or a person) only, with a reason.",
		InputSchema: object(map[string]any{
			"host":   prop("string", "The host's name, for example idaho."),
			"reason": prop("string", "Why the host goes back to work, in a sentence."),
		}, "host", "reason"),
	}
}

func (t resumeBuildHost) Call(ctx context.Context, actor domain.Actor, raw json.RawMessage) (string, error) {
	return setBuildHostPaused(ctx, t.s, actor, raw, false)
}

func setBuildHostPaused(ctx context.Context, s Services, actor domain.Actor, raw json.RawMessage, paused bool) (string, error) {
	var args struct {
		Host   string `json:"host"`
		Reason string `json:"reason"`
	}
	if err := decodeArguments(raw, &args); err != nil {
		return "", err
	}
	host, err := s.BuildHosts.SetPaused(ctx, actor, args.Host, paused, args.Reason)
	if err != nil {
		return "", err
	}
	if !host.Enabled {
		running := len(host.RunningJobIDs)
		return fmt.Sprintf("%s is paused: it claims no new jobs and finishes the %d it was running at its last heartbeat.", host.Name, running), nil
	}
	return fmt.Sprintf("%s is claiming build jobs again.", host.Name), nil
}

type rehomeRepo struct{ s Services }

func (rehomeRepo) Definition() Definition {
	return Definition{
		Name: "rehome_repo",
		Description: "Move a repo to another host, for example from GitHub to Forgejo. The repo keeps its id, tickets, settings, build targets and history; " +
			"it takes over the hosting identity of onto_repo_id, the new host's copy the board synced, which is then removed. " +
			"If that copy already has tickets, the repo's tickets, work links and quarantined tests move onto the copy instead, which keeps its own settings and build targets; " +
			"refused when both have merged tickets. " +
			"Push every branch to the new host first. Delegate token (or a person) only, with a reason.",
		InputSchema: object(map[string]any{
			"repo_id":      prop("integer", "The repo whose tickets and settings move (see list_repos)."),
			"onto_repo_id": prop("integer", "The new host's copy of it, as synced from that host."),
			"reason":       prop("string", "Why the repo moves, in a sentence."),
		}, "repo_id", "onto_repo_id", "reason"),
	}
}

func (t rehomeRepo) Call(ctx context.Context, actor domain.Actor, raw json.RawMessage) (string, error) {
	var args struct {
		RepoID     int64  `json:"repo_id"`
		OntoRepoID int64  `json:"onto_repo_id"`
		Reason     string `json:"reason"`
	}
	if err := decodeArguments(raw, &args); err != nil {
		return "", err
	}
	repo, err := t.s.Repos.Rehome(ctx, actor, args.RepoID, args.OntoRepoID, args.Reason)
	if err != nil {
		return "", err
	}
	if repo.ID != args.RepoID {
		return fmt.Sprintf("Repo %d's tickets moved onto repo %d, %s on %s (%s), which kept its own settings.", args.RepoID, repo.ID, repo.FullName, repo.Provider, repo.URL), nil
	}
	return fmt.Sprintf("Repo %d is now %s on %s (%s); its tickets and settings came with it.", repo.ID, repo.FullName, repo.Provider, repo.URL), nil
}
