package domain

import "time"

// ArchiveAfter is how long a deployed ticket stays on the board. After that
// the board stops listing it; nothing is deleted.
const ArchiveAfter = 30 * 24 * time.Hour

// Archive takes a deployed ticket off the board and reports whether that
// changed anything. Moving the ticket to another lane brings it back.
func (t *Ticket) Archive(now time.Time) (bool, error) {
	if t.Lane != LaneDeployed {
		return false, Conflictf("ticket %d is not deployed, so it can't be archived", t.ID)
	}
	if !t.ArchivedAt.IsZero() {
		return false, nil
	}
	t.ArchivedAt = now
	return true, nil
}
