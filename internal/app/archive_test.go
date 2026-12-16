package app_test

import (
	"slices"
	"testing"
	"time"

	"github.com/rbretschneider/ownership_board/internal/app"
	"github.com/rbretschneider/ownership_board/internal/domain"
)

func (f *fixture) boardIDs() []int64 {
	f.t.Helper()
	board, err := f.board.Board(f.ctx, app.RepoScope{})
	if err != nil {
		f.t.Fatalf("Board: %v", err)
	}
	var ids []int64
	for _, summary := range board.Tickets {
		ids = append(ids, summary.Ticket.ID)
	}
	slices.Sort(ids)
	return ids
}

func TestArchivedTicketsLeaveTheBoardButKeepTheirPage(t *testing.T) {
	f := newFixture(t)
	first, second, third := f.ticket("one", 0), f.ticket("two", 0), f.ticket("three", 0)
	for _, id := range []int64{first, second, third} {
		f.move(owner, id, domain.LaneDeployed, nil)
	}
	// Archiving twice, or naming a ticket twice, records it once.
	for range 2 {
		if err := f.board.Archive(f.ctx, owner, []int64{first, second, first}); err != nil {
			t.Fatalf("Archive: %v", err)
		}
	}
	if got := f.boardIDs(); !slices.Equal(got, []int64{third}) {
		t.Fatalf("board shows %v, want only %d", got, third)
	}
	detail, err := f.board.Ticket(f.ctx, first)
	if err != nil {
		t.Fatalf("Ticket: %v", err)
	}
	archived := 0
	for _, entry := range detail.Timeline {
		if entry.Type == domain.TimelineArchived {
			archived++
		}
	}
	if archived != 1 {
		t.Fatalf("%d archived entries, want 1", archived)
	}
}

func TestDeployedTicketsLeaveTheBoardAfterThirtyDays(t *testing.T) {
	f := newFixture(t)
	deployed, merged := f.ticket("shipped", 0), f.ticket("awaiting deploy", 0)
	f.move(owner, deployed, domain.LaneDeployed, nil)
	f.move(owner, merged, domain.LaneMerged, nil)
	f.clock.Advance(domain.ArchiveAfter - time.Second)
	if got := f.boardIDs(); !slices.Equal(got, []int64{deployed, merged}) {
		t.Fatalf("before 30 days the board shows %v", got)
	}
	f.clock.Advance(time.Second)
	if got := f.boardIDs(); !slices.Equal(got, []int64{merged}) {
		t.Fatalf("after 30 days the board shows %v, want only %d", got, merged)
	}
}

func TestMovingAnArchivedTicketBringsItBack(t *testing.T) {
	f := newFixture(t)
	id := f.ticket("reopened", 0)
	f.move(owner, id, domain.LaneDeployed, nil)
	if err := f.board.Archive(f.ctx, owner, []int64{id}); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	f.move(owner, id, domain.LaneTodo, nil)
	if got := f.boardIDs(); !slices.Equal(got, []int64{id}) {
		t.Fatalf("board shows %v, want %d", got, id)
	}
}

func TestArchiveIsAllOrNothingAndForPeople(t *testing.T) {
	f := newFixture(t)
	deployed, open := f.ticket("shipped", 0), f.ticket("still open", 0)
	f.move(owner, deployed, domain.LaneDeployed, nil)
	requireErrorKind(t, f.board.Archive(f.ctx, owner, []int64{deployed, open}), domain.KindConflict)
	requireErrorKind(t, f.board.Archive(f.ctx, owner, []int64{deployed, 999}), domain.KindNotFound)
	requireErrorKind(t, f.board.Archive(f.ctx, agent, []int64{deployed}), domain.KindForbidden)
	requireErrorKind(t, f.board.Archive(f.ctx, owner, nil), domain.KindInvalid)
	if got := f.boardIDs(); !slices.Equal(got, []int64{deployed, open}) {
		t.Fatalf("a refused archive changed the board: %v", got)
	}
}
