package app_test

import (
	"strings"
	"testing"

	"github.com/rbretschneider/ownership_board/internal/app"
	"github.com/rbretschneider/ownership_board/internal/domain"
)

func (f *fixture) delegateTicket() int64 {
	f.t.Helper()
	detail, err := f.board.CreateAutonomous(f.ctx, delegate, autonomousDraft(f.repo("acme/api").ID))
	if err != nil {
		f.t.Fatalf("CreateAutonomous: %v", err)
	}
	return detail.Ticket.ID
}

// #449 (2026-12-16): the delegate's release-order ruling was stored like any
// agent's note, so workers were told they could revisit it.
func TestDelegateDecisionsBind(t *testing.T) {
	f := newFixture(t)
	id := f.delegateTicket()

	first, err := f.decide(delegate, id, "Run the upgrade test after the merge, before the tag", nil)
	if err != nil {
		t.Fatalf("delegate decision: %v", err)
	}
	ruling := lastDecision(first)
	if ruling.Weight != domain.WeightBinding || ruling.Source != domain.DecisionFromDelegate || ruling.DecidedBy.Name != delegate.Name {
		t.Fatalf("delegate ruling stored as %+v", ruling)
	}

	_, err = f.decide(manager, id, "No upgrade test", &ruling.ID)
	requireErrorKind(t, err, domain.KindForbidden)

	second, err := f.decide(delegate, id, "Run the upgrade test on idaho before the tag", &ruling.ID)
	if err != nil {
		t.Fatalf("delegate could not replace its own ruling: %v", err)
	}
	if current := lastDecision(second); current.Weight != domain.WeightBinding {
		t.Fatalf("replacement is not binding: %+v", current)
	}

	brief := app.RenderBrief(app.BriefInput{Action: domain.ActionImplement, Detail: second})
	if !strings.Contains(brief, "[binding, delegate] decision") || !strings.Contains(brief, "cannot drop a check") {
		t.Fatal("brief does not mark the delegate's ruling and its limits")
	}
}

func TestDelegateCannotReplaceTheOwnersDecision(t *testing.T) {
	f := newFixture(t)
	id := f.delegateTicket()
	byOwner, err := f.decide(owner, id, "Ship it signed", nil)
	if err != nil {
		t.Fatalf("owner decision: %v", err)
	}
	ownersID := lastDecision(byOwner).ID
	_, err = f.decide(delegate, id, "Ship it unsigned", &ownersID)
	requireErrorKind(t, err, domain.KindForbidden)
}

func TestBoardManagerDecisionsStayContext(t *testing.T) {
	f := newFixture(t)
	detail, err := f.decide(manager, f.delegateTicket(), "Retry later", nil)
	if err != nil {
		t.Fatalf("manager decision: %v", err)
	}
	if got := lastDecision(detail); got.Weight != domain.WeightAgent || got.Source != domain.DecisionFromAgent {
		t.Fatalf("manager decision stored as %+v", got)
	}
}
