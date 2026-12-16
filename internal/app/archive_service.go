package app

import (
	"context"
	"slices"

	"github.com/rbretschneider/ownership_board/internal/domain"
)

// maxArchiveBatch bounds one "archive all", which is a single transaction.
const maxArchiveBatch = 1000

// Archive takes deployed tickets off the board, all of them or none. Only a
// person may: it is how the owner clears the column. Tickets deployed longer
// than domain.ArchiveAfter leave the board without it.
func (s *BoardService) Archive(ctx context.Context, actor domain.Actor, ids []int64) error {
	if !actor.IsHuman() {
		return domain.Forbiddenf("only a person can archive tickets")
	}
	if len(ids) == 0 {
		return domain.Invalidf("ticket_ids is required")
	}
	if len(ids) > maxArchiveBatch {
		return domain.Invalidf("archive at most %d tickets at a time", maxArchiveBatch)
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	var events []Event
	err := s.store.Write(ctx, func(repos Repos) error {
		for _, id := range ids {
			ticket, err := repos.Tickets().Get(ctx, id)
			if err != nil {
				return err
			}
			isNew, err := ticket.Archive(s.clock.Now())
			if err != nil {
				return err
			}
			if !isNew {
				continue
			}
			if err := repos.Tickets().Update(ctx, ticket); err != nil {
				return err
			}
			entry := domain.NewEntry(id, domain.TimelineArchived, actor, ticket.ArchivedAt)
			recorded, err := record(ctx, repos, ticket, []domain.TimelineEntry{entry})
			if err != nil {
				return err
			}
			events = append(events, recorded...)
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.writer.sink.Publish(ctx, events)
	return nil
}
