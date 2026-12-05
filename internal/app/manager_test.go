package app_test

import (
	"testing"
	"time"

	"github.com/rbretschneider/ownership_board/internal/app"
	"github.com/rbretschneider/ownership_board/internal/domain"
)

var manager = domain.Actor{Kind: domain.ActorAgent, ID: 77, Name: "board-manager", IsManager: true}

func TestTheManagerKeepsAutonomousTicketsMovingWithoutALease(t *testing.T) {
	f := newFixture(t)
	api := f.repo("acme/api")
	auto, err := f.board.Create(f.ctx, owner, domain.TicketDraft{Kind: "story", Title: "autopilot", RepoID: api.ID, IsAutonomous: true})
	if err != nil {
		t.Fatalf("create autonomous: %v", err)
	}
	id := auto.Ticket.ID
	if _, err := f.board.Block(f.ctx, manager, id, "loops on the same CI failure"); err != nil {
		t.Fatalf("manager parks an autonomous ticket: %v", err)
	}
	flags, err := f.board.ManagerFlags(f.ctx, manager, app.RepoScope{})
	if err != nil {
		t.Fatalf("flags: %v", err)
	}
	if len(flags) != 1 || flags[0].TicketID != id || flags[0].Kind != domain.FlagEscalated {
		t.Fatalf("flags = %+v, want one escalated flag for #%d", flags, id)
	}
	if _, err := f.board.Comment(f.ctx, manager, id, "Direction: fix the parser, keep every test."); err != nil {
		t.Fatalf("manager comments without a lease: %v", err)
	}
	if _, err := f.board.Unblock(f.ctx, manager, id, "cause fixed on main"); err != nil {
		t.Fatalf("manager unblocks: %v", err)
	}
	if flags, _ := f.board.ManagerFlags(f.ctx, manager, app.RepoScope{}); len(flags) != 0 {
		t.Fatalf("flags after unblock = %+v, want none", flags)
	}
}

func TestTheManagerMakesAStoryWaitWithoutAskingTheOwner(t *testing.T) {
	f := newFixture(t)
	api := f.repo("acme/api")
	fix, err := f.board.Create(f.ctx, owner, domain.TicketDraft{Kind: "bug", Title: "harness fix", RepoID: api.ID, IsAutonomous: true})
	if err != nil {
		t.Fatalf("create fix: %v", err)
	}
	story, err := f.board.Create(f.ctx, owner, domain.TicketDraft{Kind: "story", Title: "story", RepoID: api.ID, IsAutonomous: true})
	if err != nil {
		t.Fatalf("create story: %v", err)
	}
	detail, err := f.board.LinkTickets(f.ctx, manager, story.Ticket.ID, "depends_on", fix.Ticket.ID)
	if err != nil {
		t.Fatalf("manager links the story to its fix: %v", err)
	}
	if detail.Ticket.NeedsOwner(detail.OpenQuestions) || len(detail.WaitingOn) != 1 {
		t.Fatalf("needs owner=%v waiting on=%v, want the story waiting on the fix without the owner", detail.Ticket.NeedsOwner(detail.OpenQuestions), detail.WaitingOn)
	}
}

func TestTheManagerHasNoAuthorityOverOrdinaryTickets(t *testing.T) {
	f := newFixture(t)
	api := f.repo("acme/api")
	plain, err := f.board.Create(f.ctx, owner, domain.TicketDraft{Kind: "story", Title: "owner reviews this", RepoID: api.ID})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	_, err = f.board.Block(f.ctx, manager, plain.Ticket.ID, "nope")
	requireErrorKind(t, err, domain.KindForbidden)
	_, err = f.board.Comment(f.ctx, manager, plain.Ticket.ID, "nope")
	requireErrorKind(t, err, domain.KindForbidden)
}

// 2026-11-29: the owner's chat agent (a delegate token) kept handing routine
// moves back to the owner: answering a stuck worker, commenting, linking
// follow-ups. On autonomous tickets it now has the manager's reach; ordinary
// tickets still need the lease, and the manager's own bookkeeping stays its own.
func TestADelegateKeepsAutonomousTicketsMovingLikeTheManager(t *testing.T) {
	f := newFixture(t)
	api := f.repo("acme/api")
	auto, err := f.board.Create(f.ctx, owner, domain.TicketDraft{Kind: "story", Title: "autopilot", RepoID: api.ID, IsAutonomous: true})
	if err != nil {
		t.Fatalf("create autonomous: %v", err)
	}
	id := auto.Ticket.ID
	follow, err := f.board.Create(f.ctx, owner, domain.TicketDraft{Kind: "story", Title: "follow-up", RepoID: api.ID, IsAutonomous: true})
	if err != nil {
		t.Fatalf("create follow-up: %v", err)
	}
	if _, err := f.board.Comment(f.ctx, delegate, id, "Direction: fix the circle pick, keep every test."); err != nil {
		t.Fatalf("delegate comments without a lease: %v", err)
	}
	if _, err := f.board.LinkTickets(f.ctx, delegate, follow.Ticket.ID, "follow_up_of", id); err != nil {
		t.Fatalf("delegate links a follow-up without a lease: %v", err)
	}
	if _, err := f.board.Block(f.ctx, delegate, id, "loops on the same failure"); err != nil {
		t.Fatalf("delegate parks an autonomous ticket: %v", err)
	}
	if _, err := f.board.ManagerFlags(f.ctx, delegate, app.RepoScope{}); err != nil {
		t.Fatalf("delegate reads the manager's flags: %v", err)
	}
	if _, err := f.board.Unblock(f.ctx, delegate, id, "cause fixed"); err != nil {
		t.Fatalf("delegate unblocks: %v", err)
	}
	_, err = f.board.RecordManagerUsage(f.ctx, delegate, app.ManagerSessionInput{CostUSD: 1})
	requireErrorKind(t, err, domain.KindForbidden)

	plain, err := f.board.Create(f.ctx, owner, domain.TicketDraft{Kind: "story", Title: "owner reviews this", RepoID: api.ID})
	if err != nil {
		t.Fatalf("create ordinary: %v", err)
	}
	// Commenting is open to the delegate on every ticket
	// (TestDelegateCommentsOnTicketsItDoesNotHold); changing an ordinary
	// ticket's state is not.
	_, err = f.board.Block(f.ctx, delegate, plain.Ticket.ID, "nope")
	requireErrorKind(t, err, domain.KindForbidden)
}

// The board manager answers only autonomous tickets; the owner's delegate may
// answer any (TestDelegateAnswersQuestionsOnAnyTicket).
func TestTheManagerMayAnswerOnlyAutonomousTickets(t *testing.T) {
	f := newFixture(t)
	id := f.ticket("idea", 0)
	asked, _ := f.agentAsk(id, ask("Mobile too?"))
	choice := 0
	_, err := f.board.Answer(f.ctx, manager, id, []domain.AnswerDraft{{QuestionID: asked.Questions[0].ID, Choice: &choice}})
	requireErrorKind(t, err, domain.KindForbidden)

	api := f.repo("acme/api")
	auto, err := f.board.Create(f.ctx, owner, domain.TicketDraft{Kind: "story", Title: "autopilot", RepoID: api.ID, IsAutonomous: true})
	if err != nil {
		t.Fatalf("create autonomous: %v", err)
	}
	// No such question: the delegate is let through and the board rejects the
	// answer itself, not the caller.
	_, err = f.board.Answer(f.ctx, delegate, auto.Ticket.ID, []domain.AnswerDraft{{QuestionID: 999999, Choice: &choice}})
	if err == nil || domain.KindOf(err) == domain.KindForbidden {
		t.Fatalf("delegate answering an autonomous ticket: err=%v, want a non-permission error", err)
	}
}

func TestOrdinaryAgentsStillCannotAnswerUnblockOrReadManagerFlags(t *testing.T) {
	f := newFixture(t)
	api := f.repo("acme/api")
	auto, err := f.board.Create(f.ctx, owner, domain.TicketDraft{Kind: "story", Title: "autopilot", RepoID: api.ID, IsAutonomous: true})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	_, err = f.board.Unblock(f.ctx, agent, auto.Ticket.ID, "")
	requireErrorKind(t, err, domain.KindForbidden)
	choice := 0
	_, err = f.board.Answer(f.ctx, agent, auto.Ticket.ID, []domain.AnswerDraft{{QuestionID: 1, Choice: &choice}})
	requireErrorKind(t, err, domain.KindForbidden)
	_, err = f.board.ManagerFlags(f.ctx, agent, app.RepoScope{})
	requireErrorKind(t, err, domain.KindForbidden)
	_, err = f.board.RecordManagerUsage(f.ctx, agent, app.ManagerSessionInput{CostUSD: 1})
	requireErrorKind(t, err, domain.KindForbidden)
}

func TestTheManagerRecordsItsSpendAgainstTheDailyBudget(t *testing.T) {
	f := newFixture(t)
	status, err := f.board.RecordManagerUsage(f.ctx, manager, app.ManagerSessionInput{CostUSD: 1.25, Model: "sonnet", Summary: "MANAGER SUMMARY: #49 cycling, direction given"})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	status, err = f.board.RecordManagerUsage(f.ctx, manager, app.ManagerSessionInput{CostUSD: 0.75, Model: "opus"})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if status.Today.Sessions != 2 || status.Today.CostUSD != 2 || status.RemainingUSD != float64(domain.DefaultManagerDailyBudgetUSD)-2 {
		t.Fatalf("status = %+v, want 2 sessions, $2 spent, $%d-2 left", status, domain.DefaultManagerDailyBudgetUSD)
	}
}

func TestTheOwnerCanSwitchTheManagersDailyBudgetOff(t *testing.T) {
	f := newFixture(t)
	zero, off, on := 0, true, false
	if _, err := f.board.UpdateSettings(f.ctx, owner, domain.SettingsEdit{ManagerDailyBudgetUSD: &zero}); err != nil {
		t.Fatal(err)
	}
	status, err := f.board.RecordManagerUsage(f.ctx, manager, app.ManagerSessionInput{CostUSD: 3, Model: "fable"})
	if err != nil {
		t.Fatal(err)
	}
	if status.CanSpend() {
		t.Fatalf("a spent budget still allows sessions: %+v", status)
	}
	settings, err := f.board.UpdateSettings(f.ctx, owner, domain.SettingsEdit{ManagerBudgetOff: &off})
	if err != nil || !settings.ManagerBudgetOff {
		t.Fatalf("switch off: %+v, %v", settings, err)
	}
	if status, err = f.board.ManagerStatus(f.ctx, manager); err != nil || !status.CanSpend() || status.Today.CostUSD != 3 {
		t.Fatalf("with the budget off the manager must always run and still count spend: %+v, %v", status, err)
	}
	if _, err = f.board.UpdateSettings(f.ctx, owner, domain.SettingsEdit{ManagerBudgetOff: &on}); err != nil {
		t.Fatal(err)
	}
	if status, err = f.board.ManagerStatus(f.ctx, manager); err != nil || status.CanSpend() {
		t.Fatalf("switching the budget back on restores the cap: %+v, %v", status, err)
	}
}

func TestTheOwnerReadsTheManagersSessionsNewestFirst(t *testing.T) {
	f := newFixture(t)
	if _, err := f.board.RecordManagerUsage(f.ctx, manager, app.ManagerSessionInput{CostUSD: 0.25, Model: "sonnet", Summary: "first"}); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(time.Minute)
	if _, err := f.board.RecordManagerUsage(f.ctx, manager, app.ManagerSessionInput{CostUSD: 0.5, Model: "opus", Summary: "second"}); err != nil {
		t.Fatal(err)
	}
	sessions, err := f.board.ManagerSessions(f.ctx, owner, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 2 || sessions[0].Summary != "second" || sessions[0].Model != "opus" || sessions[1].Summary != "first" {
		t.Fatalf("sessions = %+v, want second then first", sessions)
	}
	_, err = f.board.ManagerSessions(f.ctx, agent, 10)
	requireErrorKind(t, err, domain.KindForbidden)
}
