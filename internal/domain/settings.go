package domain

import (
	"strconv"
	"strings"
)

// SettingAutonomousInFlightCap is the stored key of
// BoardSettings.AutonomousInFlightCap.
const SettingAutonomousInFlightCap = "autonomous_in_flight_cap"

const SettingCodexWorkers = "codex_workers"
const SettingWindowsRunnerEnabled = "windows_runner_enabled"
const SettingWindowsParallelBuilds = "windows_parallel_builds"
const MaxCodexWorkers = 6
const MaxClaudeWorkers = 6
const MaxLocalWorkers = 6
const SettingClaudeWorkers = "claude_workers"

// SettingLocalWorkers sizes the pool of workers running a local model on the
// board's own hardware ("qwen" worker ids). Zero stands every one down.
const SettingLocalWorkers = "local_workers"
const SettingCodexWeeklyLimit = "codex_weekly_limit"
const SettingClaudeWeeklyLimit = "claude_weekly_limit"

// Board manager settings. The manager is an agent that keeps autonomous
// tickets moving cheaply: it answers their escalations, clears blockers and
// stops cycles, and it stays inside a daily spend budget.
const (
	SettingManagerEnabled        = "manager_enabled"
	SettingManagerBuildCap       = "manager_build_cap"
	SettingManagerStallMinutes   = "manager_stall_minutes"
	SettingManagerDailyBudgetUSD = "manager_daily_budget_usd"
	SettingManagerBudgetOff      = "manager_budget_off"
)

// Bounds and defaults of the manager settings.
const (
	DefaultManagerBuildCap       = 5
	MinManagerBuildCap           = 1
	MaxManagerBuildCap           = 50
	DefaultManagerStallMinutes   = 120
	MinManagerStallMinutes       = 15
	MaxManagerStallMinutes       = 2880
	DefaultManagerDailyBudgetUSD = 10
	MaxManagerDailyBudgetUSD     = 500
)

// Bounds of the in-flight cap. Zero is not allowed: a cap that stops every
// autonomous ticket would leave the queue waiting with no visible reason.
const (
	DefaultAutonomousInFlightCap = 1
	MinAutonomousInFlightCap     = 1
	MaxAutonomousInFlightCap     = 10
)

// BoardSettings are the board-wide settings people change in Settings.
type BoardSettings struct {
	WindowsParallelBuildLimit int
	WindowsParallelBuilds     int
	WindowsRunnerEnabled      bool
	CodexWorkers              int
	ClaudeWorkers             int
	// LocalWorkers sizes the local-model pool. It has no weekly usage
	// ceiling: local tokens cost nothing.
	LocalWorkers      int
	CodexWeeklyLimit  int
	ClaudeWeeklyLimit int
	// AutonomousInFlightCap is how many autonomous tickets may be in design
	// or build at once. While that many are, agents claim no further
	// autonomous ticket from Ready; other work still flows.
	AutonomousInFlightCap int
	// ReviewBy, ReviewFreshContext and ReviewAdversarial decide how an agent's
	// finished work is reviewed before it is published.
	ReviewBy           ReviewBy
	ReviewFreshContext bool
	ReviewAdversarial  bool
	// ManagerEnabled turns the board manager on. ManagerBuildCap is the build
	// count above which an autonomous ticket is flagged, ManagerStallMinutes
	// how long one may sit without movement, and ManagerDailyBudgetUSD what
	// the manager may spend per UTC day (0 means no model sessions at all).
	ManagerEnabled        bool
	ManagerBuildCap       int
	ManagerStallMinutes   int
	ManagerDailyBudgetUSD int
	// ManagerBudgetOff lifts the daily budget: the manager always runs its
	// sessions and ManagerDailyBudgetUSD is ignored until it is switched back.
	ManagerBudgetOff bool
	// LegacyWindowsRunnerEnabled and LegacyWindowsParallelBuilds are the
	// Windows settings stored before build hosts existed. They apply only
	// while no Windows build host is approved, so a board whose Windows
	// verification predates build hosts (or cannot pair one, for example
	// over plain HTTP) keeps verifying instead of silently stopping.
	LegacyWindowsRunnerEnabled  bool
	LegacyWindowsParallelBuilds int
}

// MaxLegacyWindowsParallelBuilds bounds a stored pre-build-host value.
const MaxLegacyWindowsParallelBuilds = 6

// SettingsEdit lists the settings to change; nil leaves a setting as it is.
type SettingsEdit struct {
	WindowsParallelBuilds *int
	WindowsRunnerEnabled  *bool
	CodexWorkers          *int
	ClaudeWorkers         *int
	LocalWorkers          *int
	CodexWeeklyLimit      *int
	ClaudeWeeklyLimit     *int
	AutonomousInFlightCap *int
	ReviewBy              *ReviewBy
	ReviewFreshContext    *bool
	ReviewAdversarial     *bool
	ManagerEnabled        *bool
	ManagerBuildCap       *int
	ManagerStallMinutes   *int
	ManagerDailyBudgetUSD *int
	ManagerBudgetOff      *bool
}

// DefaultBoardSettings are the settings of a new board.
func DefaultBoardSettings() BoardSettings {
	return BoardSettings{AutonomousInFlightCap: DefaultAutonomousInFlightCap, CodexWorkers: 3, LocalWorkers: 1, CodexWeeklyLimit: 100, ClaudeWeeklyLimit: 100,
		ReviewBy: ReviewByOtherModel, ReviewFreshContext: true, ReviewAdversarial: true,
		ManagerBuildCap: DefaultManagerBuildCap, ManagerStallMinutes: DefaultManagerStallMinutes,
		ManagerDailyBudgetUSD: DefaultManagerDailyBudgetUSD}
}

// managerIntField is one numeric manager setting with its bounds.
type managerIntField struct {
	name     string
	value    *int
	target   *int
	min, max int
}

// managerIntSettings lists the manager's numeric settings with their bounds.
func managerIntSettings(s *BoardSettings, e SettingsEdit) []managerIntField {
	return []managerIntField{
		{SettingManagerBuildCap, e.ManagerBuildCap, &s.ManagerBuildCap, MinManagerBuildCap, MaxManagerBuildCap},
		{SettingManagerStallMinutes, e.ManagerStallMinutes, &s.ManagerStallMinutes, MinManagerStallMinutes, MaxManagerStallMinutes},
		{SettingManagerDailyBudgetUSD, e.ManagerDailyBudgetUSD, &s.ManagerDailyBudgetUSD, 0, MaxManagerDailyBudgetUSD},
	}
}

// ManagerIntBounds returns the stored-value bounds of each numeric manager
// setting, so a store keeps the default for an unreadable or out-of-range value.
func ManagerIntBounds() map[string][2]int {
	return map[string][2]int{
		SettingManagerBuildCap:       {MinManagerBuildCap, MaxManagerBuildCap},
		SettingManagerStallMinutes:   {MinManagerStallMinutes, MaxManagerStallMinutes},
		SettingManagerDailyBudgetUSD: {0, MaxManagerDailyBudgetUSD},
	}
}

// Apply validates edit and returns the settings with it applied.
func (s BoardSettings) Apply(edit SettingsEdit) (BoardSettings, error) {
	next := s
	// Windows edits require registry context and are handled by the application service.
	if edit.WindowsParallelBuilds != nil || edit.WindowsRunnerEnabled != nil {
		return BoardSettings{}, Invalidf("Windows settings require build host validation")
	}
	if edit.CodexWorkers != nil {
		if *edit.CodexWorkers < 0 || *edit.CodexWorkers > MaxCodexWorkers {
			return BoardSettings{}, Invalidf("codex_workers must be between 0 and %d", MaxCodexWorkers)
		}
		next.CodexWorkers = *edit.CodexWorkers
	}
	for _, field := range []struct {
		name   string
		value  *int
		target *int
		max    int
	}{
		{SettingClaudeWorkers, edit.ClaudeWorkers, &next.ClaudeWorkers, MaxClaudeWorkers},
		{SettingLocalWorkers, edit.LocalWorkers, &next.LocalWorkers, MaxLocalWorkers},
		{SettingCodexWeeklyLimit, edit.CodexWeeklyLimit, &next.CodexWeeklyLimit, 100},
		{SettingClaudeWeeklyLimit, edit.ClaudeWeeklyLimit, &next.ClaudeWeeklyLimit, 100},
	} {
		if field.value != nil {
			if *field.value < 0 || *field.value > field.max {
				return BoardSettings{}, Invalidf("%s must be between 0 and %d", field.name, field.max)
			}
			*field.target = *field.value
		}
	}
	if edit.AutonomousInFlightCap != nil {
		value := *edit.AutonomousInFlightCap
		if value < MinAutonomousInFlightCap || value > MaxAutonomousInFlightCap {
			return BoardSettings{}, Invalidf("%s must be between %d and %d", SettingAutonomousInFlightCap, MinAutonomousInFlightCap, MaxAutonomousInFlightCap)
		}
		next.AutonomousInFlightCap = value
	}
	if edit.ReviewBy != nil {
		value, err := ParseReviewBy(string(*edit.ReviewBy))
		if err != nil {
			return BoardSettings{}, err
		}
		next.ReviewBy = value
	}
	if edit.ReviewFreshContext != nil {
		next.ReviewFreshContext = *edit.ReviewFreshContext
	}
	if edit.ReviewAdversarial != nil {
		next.ReviewAdversarial = *edit.ReviewAdversarial
	}
	if edit.ManagerBudgetOff != nil {
		next.ManagerBudgetOff = *edit.ManagerBudgetOff
	}
	if edit.ManagerEnabled != nil {
		next.ManagerEnabled = *edit.ManagerEnabled
	}
	for _, field := range managerIntSettings(&next, edit) {
		if field.value != nil {
			if *field.value < field.min || *field.value > field.max {
				return BoardSettings{}, Invalidf("%s must be between %d and %d", field.name, field.min, field.max)
			}
			*field.target = *field.value
		}
	}
	return next, nil
}

// ParseInFlightCap reads a stored cap. A value that is missing, unreadable or
// out of range gives the default, which is the most cautious setting, and
// false.
func ParseInFlightCap(raw string) (int, bool) {
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || value < MinAutonomousInFlightCap || value > MaxAutonomousInFlightCap {
		return DefaultAutonomousInFlightCap, false
	}
	return value, true
}

// DependencyStallsInFlightSlot reports whether "dependant depends_on
// prerequisite" would park an in-flight autonomous ticket behind an
// autonomous ticket that has not reached design yet. The prerequisite can
// only start through a claim from Ready, which the in-flight cap holds back
// while the dependant keeps its slot, so neither ticket could move again.
func DependencyStallsInFlightSlot(dependant, prerequisite Ticket) bool {
	return holdsInFlightSlot(dependant) && waitsForInFlightSlot(prerequisite)
}

// InFlightStall names the two ends of a stall a new depends_on link would
// make: Holder is an autonomous ticket in design or build, Waiter an
// autonomous ticket that has not reached design, and Holder would wait on
// Waiter through the link.
type InFlightStall struct {
	Holder, Waiter int64
}

// DependencyStall reports whether adding "from depends_on to" would make an
// in-flight autonomous ticket wait, directly or through other tickets, on an
// autonomous ticket the in-flight cap holds back. edges are the existing
// depends_on edges (dependant id to the ids it depends on) and tickets holds
// every ticket the walk may reach; an id missing from it ends that branch.
// Merged tickets end a branch too, since nothing waits on them. Each walk
// visits a ticket at most once. When several pairs would stall, the lowest
// ids are named, so the result is the same on every run.
func DependencyStall(edges map[int64][]int64, tickets map[int64]Ticket, from, to int64) (InFlightStall, bool) {
	dependants := map[int64][]int64{}
	for dependant, prerequisites := range edges {
		for _, prerequisite := range prerequisites {
			dependants[prerequisite] = append(dependants[prerequisite], dependant)
		}
	}
	holder, hasHolder := lowestReachable(dependants, tickets, from, holdsInFlightSlot)
	if !hasHolder {
		return InFlightStall{}, false
	}
	waiter, hasWaiter := lowestReachable(edges, tickets, to, waitsForInFlightSlot)
	if !hasWaiter {
		return InFlightStall{}, false
	}
	return InFlightStall{Holder: holder, Waiter: waiter}, true
}

// lowestReachable walks next from start, start included, through tickets
// that are not completed, and returns the lowest id that matches.
func lowestReachable(next map[int64][]int64, tickets map[int64]Ticket, start int64, matches func(Ticket) bool) (int64, bool) {
	var lowest int64
	isFound := false
	seen := map[int64]bool{start: true}
	queue := []int64{start}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		ticket, isKnown := tickets[current]
		if !isKnown || ticket.Stage.IsCompleted() {
			continue
		}
		if matches(ticket) && (!isFound || current < lowest) {
			lowest, isFound = current, true
		}
		for _, neighbour := range next[current] {
			if !seen[neighbour] {
				seen[neighbour] = true
				queue = append(queue, neighbour)
			}
		}
	}
	return lowest, isFound
}

// holdsInFlightSlot reports whether the ticket counts against the in-flight
// cap.
func holdsInFlightSlot(ticket Ticket) bool {
	return ticket.IsAutonomous && ticket.Stage.IsInFlight()
}

// waitsForInFlightSlot reports whether the ticket can only start through a
// claim from Ready, which the in-flight cap may hold back.
func waitsForInFlightSlot(ticket Ticket) bool {
	return ticket.IsAutonomous && ticket.Stage.Lane() == LaneTodo
}
