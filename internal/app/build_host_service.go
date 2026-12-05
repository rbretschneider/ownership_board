package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/rbretschneider/ownership_board/internal/domain"
	"github.com/rbretschneider/ownership_board/internal/secretbox"
)

type BuildHostService struct {
	store    Store
	clock    Clock
	logger   *slog.Logger
	notifier Notifier
}

func NewBuildHostService(store Store, clock Clock, logger *slog.Logger, notifier Notifier) *BuildHostService {
	if logger == nil {
		logger = slog.Default()
	}
	return &BuildHostService{store: store, clock: clock, logger: logger, notifier: notifier}
}

// PairingCodeIssue holds plaintext only until the API response is written.
type PairingCodeIssue struct {
	Code      secretbox.Secret `json:"-"`
	ExpiresAt time.Time        `json:"expires_at"`
}

func requireBuildHostHuman(actor domain.Actor) error {
	if !actor.IsHuman() || actor.ID <= 0 {
		return domain.Forbiddenf("build host management requires a signed-in person")
	}
	return nil
}

func (s *BuildHostService) List(ctx context.Context, actor domain.Actor) ([]domain.BuildHost, error) {
	if err := requireBuildHostHuman(actor); err != nil {
		return nil, err
	}
	var hosts []domain.BuildHost
	err := s.store.Read(ctx, func(r Repos) error { var err error; hosts, err = r.BuildHosts().List(ctx); return err })
	return hosts, err
}

func (s *BuildHostService) Get(ctx context.Context, actor domain.Actor, id int64) (domain.BuildHost, error) {
	if err := requireBuildHostHuman(actor); err != nil {
		return domain.BuildHost{}, err
	}
	var h domain.BuildHost
	err := s.store.Read(ctx, func(r Repos) error { var err error; h, err = r.BuildHosts().Get(ctx, id); return err })
	return h, err
}

func (s *BuildHostService) CreatePairingCode(ctx context.Context, actor domain.Actor) (PairingCodeIssue, error) {
	if err := requireBuildHostHuman(actor); err != nil {
		return PairingCodeIssue{}, err
	}
	code, err := generatePairingCode(rand.Reader)
	if err != nil {
		return PairingCodeIssue{}, fmt.Errorf("generate pairing code: %w", err)
	}
	now := s.clock.Now().UTC().Truncate(time.Millisecond)
	expires := now.Add(15 * time.Minute)
	record := domain.BuildHostPairingCode{CodeHash: fmt.Sprintf("%x", sha256.Sum256([]byte(code))), CreatedBy: actor.ID, CreatedAt: now, ExpiresAt: expires}
	if err := s.store.Write(ctx, func(r Repos) error { return r.BuildHostPairingCodes().Insert(ctx, record) }); err != nil {
		return PairingCodeIssue{}, err
	}
	s.audit(ctx, "build_host.pairing_code_issued", actor, now, 0, "expires_at", expires)
	return PairingCodeIssue{Code: secretbox.NewSecret(code), ExpiresAt: expires}, nil
}

func (s *BuildHostService) Approve(ctx context.Context, actor domain.Actor, id int64, edit domain.BuildHostEdit) (domain.BuildHost, error) {
	return s.change(ctx, actor, id, "build_host.approved", func(r Repos, h *domain.BuildHost, now time.Time) (bool, error) {
		if err := h.Approve(actor.ID, now, edit); err != nil {
			return false, err
		}
		return true, r.BuildHosts().Approve(ctx, *h)
	})
}

func (s *BuildHostService) Update(ctx context.Context, actor domain.Actor, id int64, edit domain.BuildHostEdit) (domain.BuildHost, error) {
	return s.change(ctx, actor, id, "build_host.updated", func(r Repos, h *domain.BuildHost, _ time.Time) (bool, error) {
		before := *h
		if err := h.ApplyEdit(edit); err != nil {
			return false, err
		}
		if before.Name == h.Name && slices.Equal(before.Capabilities, h.Capabilities) && before.MaxParallel == h.MaxParallel && before.Enabled == h.Enabled {
			return false, nil
		}
		return true, r.BuildHosts().Update(ctx, *h)
	})
}

func (s *BuildHostService) Revoke(ctx context.Context, actor domain.Actor, id int64) (domain.BuildHost, error) {
	return s.change(ctx, actor, id, "build_host.revoked", func(r Repos, h *domain.BuildHost, now time.Time) (bool, error) {
		if h.Status == domain.BuildHostRevoked {
			return false, nil
		}
		h.Revoke(now)
		return true, r.BuildHosts().Revoke(ctx, id, now)
	})
}

// maxCapabilityReason bounds the reason an agent gives for retagging a host.
const maxCapabilityReason = 500

// SetCapabilities replaces the capability tags of the host named name, so build
// jobs that require a tag (a GPU, a desktop session, audio devices) land only
// where they can run. A person or the owner's delegate agent may do it; the
// agent must say why, and every change is logged with that reason. Nothing else
// about the host changes. (Ryan, 2026-12-02: a second Windows host without a GPU
// was about to join, and makercad's GL jobs required no tag at all.)
func (s *BuildHostService) SetCapabilities(ctx context.Context, actor domain.Actor, name string, capabilities []string, reason string) (domain.BuildHost, error) {
	if !actor.IsHuman() && !(actor.IsAgent() && actor.IsDelegate) {
		return domain.BuildHost{}, domain.Forbiddenf("only a person or the owner's delegate agent can retag a build host")
	}
	reason = strings.TrimSpace(reason)
	if actor.IsAgent() && reason == "" {
		return domain.BuildHost{}, domain.Invalidf("reason is required: say why the host's tags change")
	}
	if len(reason) > maxCapabilityReason {
		return domain.BuildHost{}, domain.Invalidf("reason is at most %d bytes", maxCapabilityReason)
	}
	if capabilities == nil {
		capabilities = []string{}
	}
	var h domain.BuildHost
	var before []string
	changed := false
	now := s.clock.Now().UTC().Truncate(time.Millisecond)
	err := s.store.Write(ctx, func(r Repos) error {
		var err error
		if h, err = hostNamed(ctx, r, name); err != nil {
			return err
		}
		before = slices.Clone(h.Capabilities)
		if err := h.ApplyEdit(domain.BuildHostEdit{Capabilities: &capabilities}); err != nil {
			return err
		}
		if slices.Equal(before, h.Capabilities) {
			return nil
		}
		changed = true
		return r.BuildHosts().Update(ctx, h)
	})
	if err != nil {
		return domain.BuildHost{}, err
	}
	if changed {
		s.audit(ctx, "build_host.capabilities_set", actor, now, h.ID, "name", h.Name, "before", before, "capabilities", h.Capabilities, "reason", reason)
	}
	return h, nil
}

// SetPaused pauses or resumes the host named name. A paused host claims no new
// build jobs; the jobs it is running finish and report as usual, so the host
// drains. That is how an operator upgrades a busy host's agent without losing
// hours of work: pause, wait for its running jobs to end, upgrade, resume. A
// person or the owner's delegate agent may do it; the agent must say why, and
// every change is logged with who did it and that reason. (Ryan, 2026-12-05:
// idaho never went idle long enough for its agent 1.3 upgrade, and only the
// web UI could stop it claiming.)
func (s *BuildHostService) SetPaused(ctx context.Context, actor domain.Actor, name string, paused bool, reason string) (domain.BuildHost, error) {
	if !actor.IsHuman() && !(actor.IsAgent() && actor.IsDelegate) {
		return domain.BuildHost{}, domain.Forbiddenf("only a person or the owner's delegate agent can pause or resume a build host")
	}
	reason = strings.TrimSpace(reason)
	if actor.IsAgent() && reason == "" {
		return domain.BuildHost{}, domain.Invalidf("reason is required: say why the host is paused or resumed")
	}
	if len(reason) > maxCapabilityReason {
		return domain.BuildHost{}, domain.Invalidf("reason is at most %d bytes", maxCapabilityReason)
	}
	enabled := !paused
	var h domain.BuildHost
	changed := false
	now := s.clock.Now().UTC().Truncate(time.Millisecond)
	err := s.store.Write(ctx, func(r Repos) error {
		var err error
		if h, err = hostNamed(ctx, r, name); err != nil {
			return err
		}
		if h.Enabled == enabled {
			return nil
		}
		if err := h.ApplyEdit(domain.BuildHostEdit{Enabled: &enabled}); err != nil {
			return err
		}
		changed = true
		return r.BuildHosts().Update(ctx, h)
	})
	if err != nil {
		return domain.BuildHost{}, err
	}
	if changed {
		event := "build_host.resumed"
		if paused {
			event = "build_host.paused"
		}
		s.audit(ctx, event, actor, now, h.ID, "name", h.Name, "enabled", h.Enabled, "reason", reason)
	}
	return h, nil
}

// hostNamed finds a build host by name, ignoring case; the error lists the
// hosts there are, so an agent can correct a typo.
func hostNamed(ctx context.Context, r Repos, name string) (domain.BuildHost, error) {
	hosts, err := r.BuildHosts().List(ctx)
	if err != nil {
		return domain.BuildHost{}, err
	}
	names := make([]string, 0, len(hosts))
	for _, candidate := range hosts {
		names = append(names, candidate.Name)
		if strings.EqualFold(candidate.Name, strings.TrimSpace(name)) {
			return candidate, nil
		}
	}
	return domain.BuildHost{}, domain.NotFoundf("no build host named %q; hosts: %s", name, strings.Join(names, ", "))
}

func (s *BuildHostService) change(ctx context.Context, actor domain.Actor, id int64, event string, fn func(Repos, *domain.BuildHost, time.Time) (bool, error)) (domain.BuildHost, error) {
	if err := requireBuildHostHuman(actor); err != nil {
		return domain.BuildHost{}, err
	}
	var h domain.BuildHost
	var changed bool
	var now time.Time
	err := s.store.Write(ctx, func(r Repos) error {
		var err error
		h, err = r.BuildHosts().Get(ctx, id)
		if err != nil {
			return err
		}
		now = s.clock.Now().UTC().Truncate(time.Millisecond)
		changed, err = fn(r, &h, now)
		return err
	})
	if err != nil {
		return domain.BuildHost{}, err
	}
	if changed {
		s.audit(ctx, event, actor, now, id, "name", h.Name, "capabilities", h.Capabilities, "max_parallel", h.MaxParallel, "enabled", h.Enabled)
	}
	return h, nil
}

func (s *BuildHostService) audit(ctx context.Context, event string, actor domain.Actor, now time.Time, hostID int64, fields ...any) {
	args := []any{"actor_id", actor.ID, "actor_name", actor.Name, "event_time", now}
	if hostID != 0 {
		args = append(args, "host_id", hostID)
	}
	args = append(args, fields...)
	s.logger.InfoContext(ctx, event, args...)
}
