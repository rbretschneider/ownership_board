package app_test

import (
	"testing"

	"github.com/rbretschneider/ownership_board/internal/domain"
)

func TestDelegateDeletesATicketWithAReason(t *testing.T) {
	f := newFixture(t)
	keep, doomed := f.ticket("keep", 0), f.ticket("duplicate", 0)
	if _, err := f.board.LinkTickets(f.ctx, owner, doomed, string(domain.RelationFollowUpOf), keep); err != nil {
		t.Fatalf("link: %v", err)
	}
	reason := "duplicate of #1; owner agreed in chat"
	if err := f.board.Delete(f.ctx, delegate, doomed, reason); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := f.board.Ticket(f.ctx, doomed); domain.KindOf(err) != domain.KindNotFound {
		t.Fatalf("deleted ticket still readable: %v", err)
	}
	detail := f.detail(keep)
	note := detail.Timeline[len(detail.Timeline)-1]
	if note.Data["deleted"] != true || note.Data["reason"] != reason {
		t.Fatalf("note on linked ticket = %+v", note)
	}
	last := f.events.events[len(f.events.events)-1]
	if last.Type != domain.TimelineDeleted || last.Detail != reason || last.Actor.Name != delegate.Name {
		t.Fatalf("deleted event = %+v", last)
	}
}

func TestOnlyTheOwnerOrTheDelegateDeletesTickets(t *testing.T) {
	f := newFixture(t)
	id := f.ticket("stays", 0)
	requireErrorKind(t, f.board.Delete(f.ctx, delegate, id, "  "), domain.KindInvalid)
	requireErrorKind(t, f.board.Delete(f.ctx, manager, id, "manager tidying up"), domain.KindForbidden)
	requireErrorKind(t, f.board.Delete(f.ctx, agent, id, "worker tidying up"), domain.KindForbidden)
	if _, err := f.board.Ticket(f.ctx, id); err != nil {
		t.Fatalf("refused deletes removed the ticket: %v", err)
	}
}

func TestDelegateCommentsOnTicketsItDoesNotHold(t *testing.T) {
	f := newFixture(t)
	id := f.ticket("held by nobody", 0)
	_, err := f.board.Comment(f.ctx, agent, id, "worker without a lease")
	requireErrorKind(t, err, domain.KindForbidden)
	detail, err := f.board.Comment(f.ctx, delegate, id, "split this into two stories")
	if err != nil {
		t.Fatalf("delegate comment: %v", err)
	}
	last := detail.Timeline[len(detail.Timeline)-1]
	if last.Type != domain.TimelineComment || last.Body != "split this into two stories" || last.Actor.Name != delegate.Name {
		t.Fatalf("last entry = %+v", last)
	}
}

func TestDelegateAnswersQuestionsOnAnyTicket(t *testing.T) {
	f := newFixture(t)
	id := f.ticket("ordinary, not autonomous", 0)
	asked, err := f.agentAsk(id, ask("Ship it?"))
	if err != nil {
		t.Fatalf("ask: %v", err)
	}
	answer := []domain.AnswerDraft{{QuestionID: asked.Questions[0].ID, Text: "yes, ship it"}}
	_, err = f.board.Answer(f.ctx, manager, id, answer)
	requireErrorKind(t, err, domain.KindForbidden)
	detail, err := f.board.Answer(f.ctx, delegate, id, answer)
	if err != nil {
		t.Fatalf("delegate answer: %v", err)
	}
	if detail.OpenQuestions != 0 {
		t.Fatalf("open questions = %d after the delegate answered", detail.OpenQuestions)
	}
}
