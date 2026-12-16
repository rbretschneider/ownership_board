package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/rbretschneider/ownership_board/internal/app"
	"github.com/rbretschneider/ownership_board/internal/domain"
)

type ticketRepo struct {
	q querier
}

const ticketColumns = `id, repo_id, kind, title, body, spec, design, lane, stage, rank, pr_url, branch, blocked_reason,
	spec_revision, design_revision, approved_spec_revision, approved_design_revision,
	lease_holder, lease_expires_at, created_by, created_at, updated_at, lane_changed_at, is_autonomous, work_model, is_health_check, health_check_merge_sequence, account, archived_at`

func (r ticketRepo) Get(ctx context.Context, id int64) (domain.Ticket, error) {
	row := r.q.QueryRowContext(ctx, `SELECT `+ticketColumns+` FROM tickets WHERE id = ?`, id)
	ticket, err := scanTicket(row)
	return ticket, notFoundOr(err, "ticket %d does not exist", id)
}

func (r ticketRepo) List(ctx context.Context, filter app.TicketFilter) ([]domain.Ticket, error) {
	clause, args := filterClause(filter)
	rows, err := r.q.QueryContext(ctx, `SELECT `+ticketColumns+` FROM tickets WHERE `+clause+` ORDER BY lane, rank`, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list tickets: %w", err)
	}
	defer rows.Close()
	var tickets []domain.Ticket
	for rows.Next() {
		ticket, err := scanTicket(rows)
		if err != nil {
			return nil, err
		}
		tickets = append(tickets, ticket)
	}
	return tickets, rows.Err()
}

func (r ticketRepo) Insert(ctx context.Context, ticket *domain.Ticket) error {
	result, err := r.q.ExecContext(ctx,
		`INSERT INTO tickets (repo_id, kind, title, body, spec, design, lane, stage, rank, pr_url, branch, blocked_reason,
			spec_revision, design_revision, approved_spec_revision, approved_design_revision,
			lease_holder, lease_expires_at, created_by, created_at, updated_at, lane_changed_at, is_autonomous, work_model, is_health_check, health_check_merge_sequence, account, archived_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ticketValues(*ticket)...)
	if err != nil {
		return fmt.Errorf("sqlite: insert ticket: %w", err)
	}
	ticket.ID, err = result.LastInsertId()
	return err
}

func (r ticketRepo) Update(ctx context.Context, ticket domain.Ticket) error {
	args := append(ticketValues(ticket), ticket.ID)
	_, err := r.q.ExecContext(ctx,
		`UPDATE tickets SET repo_id = ?, kind = ?, title = ?, body = ?, spec = ?, design = ?, lane = ?, stage = ?, rank = ?,
			pr_url = ?, branch = ?, blocked_reason = ?, spec_revision = ?, design_revision = ?,
			approved_spec_revision = ?, approved_design_revision = ?, lease_holder = ?, lease_expires_at = ?, created_by = ?,
			created_at = ?, updated_at = ?, lane_changed_at = ?, is_autonomous = ?, work_model = ?, is_health_check = ?, health_check_merge_sequence = ?, account = ?, archived_at = ?
		 WHERE id = ?`, args...)
	if err != nil {
		return fmt.Errorf("sqlite: update ticket %d: %w", ticket.ID, err)
	}
	return nil
}

func (r ticketRepo) Delete(ctx context.Context, id int64) error {
	// build_jobs references tickets without ON DELETE CASCADE (every other child table
	// cascades), so a ticket that ever ran a Windows job could not be deleted (2026-11-14:
	// #158, "FOREIGN KEY constraint failed"). Its jobs are history of the ticket; remove them
	// in the same transaction. A running job's host sees it gone on its next report.
	if _, err := r.q.ExecContext(ctx, `DELETE FROM build_jobs WHERE ticket_id = ?`, id); err != nil {
		return fmt.Errorf("sqlite: delete build jobs of ticket %d: %w", id, err)
	}
	if _, err := r.q.ExecContext(ctx, `DELETE FROM tickets WHERE id = ?`, id); err != nil {
		return fmt.Errorf("sqlite: delete ticket %d: %w", id, err)
	}
	return nil
}

func (r ticketRepo) LaneOrder(ctx context.Context, lane domain.Lane) ([]app.RankedTicket, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT id, rank FROM tickets WHERE lane = ? ORDER BY rank, id`, string(lane))
	if err != nil {
		return nil, fmt.Errorf("sqlite: lane order: %w", err)
	}
	defer rows.Close()
	var order []app.RankedTicket
	for rows.Next() {
		var ranked app.RankedTicket
		if err := rows.Scan(&ranked.ID, &ranked.Rank); err != nil {
			return nil, err
		}
		order = append(order, ranked)
	}
	return order, rows.Err()
}

func (r ticketRepo) SetRank(ctx context.Context, id int64, rank float64) error {
	if _, err := r.q.ExecContext(ctx, `UPDATE tickets SET rank = ? WHERE id = ?`, rank, id); err != nil {
		return fmt.Errorf("sqlite: set rank of ticket %d: %w", id, err)
	}
	return nil
}

// unmetDependency is true for a depends_on target that has not merged.
const unmetDependency = `dep.stage NOT IN ('done', 'deploying', 'deployed')`

// designAheadUnmet is true for a dependency that keeps a ticket from being
// designed. A design may start once every dependency is being built on a
// branch or is in review (2026-11-10, owner): the design is written while
// the slow Windows queue holds the dependency, and the build still waits for
// it to merge. Only started work counts, so designing ahead goes one level
// deep and never chains through other designed-ahead tickets.
const designAheadUnmet = unmetDependency + ` AND dep.stage <> 'pr' AND NOT (dep.stage = 'build' AND dep.branch <> '')`

func (r ticketRepo) NextClaimable(ctx context.Context, stage domain.Stage, filter app.TicketFilter, now time.Time) (domain.Ticket, bool, error) {
	clause, filterArgs := filterClause(filter)
	args := append([]any{string(stage), formatTime(now)}, filterArgs...)
	unmet := unmetDependency
	if stage == domain.StageReady || stage == domain.StageDesign {
		unmet = designAheadUnmet
	}
	row := r.q.QueryRowContext(ctx,
		`SELECT `+ticketColumns+` FROM tickets
		 WHERE stage = ? AND blocked_reason = '' AND (lease_holder = '' OR lease_expires_at <= ?)
		   AND NOT EXISTS (SELECT 1 FROM questions q WHERE q.ticket_id = tickets.id AND q.answered_at IS NULL)
		   AND NOT EXISTS (SELECT 1 FROM relations r JOIN tickets dep ON dep.id = r.to_id
		                   WHERE r.from_id = tickets.id AND r.kind = 'depends_on' AND `+unmet+`)
		   AND `+clause+`
		 ORDER BY rank, id LIMIT 1`, args...)
	ticket, err := scanTicket(row)
	if err == sql.ErrNoRows {
		return domain.Ticket{}, false, nil
	}
	return ticket, err == nil, err
}

func (r ticketRepo) CountInFlightAutonomous(ctx context.Context) (int, error) {
	// A designed-ahead build that waits for a dependency to merge holds no
	// worker and no Windows slot, so it does not count against the cap.
	return countRows(ctx, r.q, `SELECT COUNT(*) FROM tickets WHERE is_autonomous = 1 AND stage IN ('design', 'build')
		AND NOT (stage = 'build' AND branch = '' AND EXISTS (SELECT 1 FROM relations r JOIN tickets dep ON dep.id = r.to_id
		         WHERE r.from_id = tickets.id AND r.kind = 'depends_on' AND `+unmetDependency+`))`)
}

// InFlightAutonomousByRepo counts the tickets CountInFlightAutonomous counts,
// per repo (0 for tickets without one).
func (r ticketRepo) InFlightAutonomousByRepo(ctx context.Context) (map[int64]int, error) {
	return countByRepo(ctx, r.q, `SELECT COALESCE(repo_id, 0), COUNT(*) FROM tickets WHERE is_autonomous = 1 AND stage IN ('design', 'build')
		AND NOT (stage = 'build' AND branch = '' AND EXISTS (SELECT 1 FROM relations r JOIN tickets dep ON dep.id = r.to_id
		         WHERE r.from_id = tickets.id AND r.kind = 'depends_on' AND `+unmetDependency+`))
		GROUP BY COALESCE(repo_id, 0)`)
}

// LeasedByRepo counts the tickets a worker holds a live lease on, per repo
// (0 for tickets without one).
func (r ticketRepo) LeasedByRepo(ctx context.Context, now time.Time) (map[int64]int, error) {
	return countByRepo(ctx, r.q, `SELECT COALESCE(repo_id, 0), COUNT(*) FROM tickets
		WHERE lease_holder <> '' AND lease_expires_at > ? GROUP BY COALESCE(repo_id, 0)`, formatTime(now))
}

func countByRepo(ctx context.Context, q querier, query string, args ...any) (map[int64]int, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[int64]int{}
	for rows.Next() {
		var repo int64
		var n int
		if err := rows.Scan(&repo, &n); err != nil {
			return nil, err
		}
		counts[repo] = n
	}
	return counts, rows.Err()
}

// CountAutonomousFiledSince compares stored times as text, which is correct
// because they are fixed-width UTC.
func (r ticketRepo) CountAutonomousFiledSince(ctx context.Context, createdBy string, since time.Time) (int, error) {
	return countRows(ctx, r.q, `SELECT COUNT(*) FROM tickets WHERE is_autonomous = 1 AND created_by = ? AND created_at > ?`,
		createdBy, formatTime(since))
}

func ticketValues(t domain.Ticket) []any {
	holder, expires := "", ""
	if t.Lease != nil {
		holder, expires = t.Lease.Holder, formatTime(t.Lease.ExpiresAt)
	}
	archived := ""
	if !t.ArchivedAt.IsZero() {
		archived = formatTime(t.ArchivedAt)
	}
	return []any{
		nullableID(t.RepoID), string(t.Kind), t.Title, t.Body, t.Spec, t.Design, string(t.Lane), string(t.Stage), t.Rank,
		t.PRURL, t.Branch, t.BlockedReason, t.SpecRevision, t.DesignRevision, t.ApprovedSpecRevision, t.ApprovedDesignRevision,
		holder, expires, t.CreatedBy, formatTime(t.CreatedAt), formatTime(t.UpdatedAt), formatTime(t.LaneChangedAt), t.IsAutonomous, t.WorkModel, t.IsHealthCheck, nullableID(t.HealthCheckMergeSequence), string(t.Account), archived,
	}
}

// filterClause turns a filter into a WHERE fragment. Only "?" placeholders and
// constant fragments are generated; every value travels as a bound argument.
func filterClause(filter app.TicketFilter) (string, []any) {
	clause, args := scopeClause(filter)
	if filter.ExcludeAutonomous || len(filter.AutonomousFullRepoIDs) > 0 {
		// Bugs repair main, which held-back stories need before they can merge, and
		// pipeline stories (CI, verification) speed up every other ticket, so neither
		// waits for an autonomous slot (2026-12-01: #326, a 20-minute verification
		// speed-up, waited 12 h behind feature work).
		clause += " AND (is_autonomous = 0 OR kind = 'bug'"
		for _, prefix := range domain.PipelinePathPrefixes {
			clause += " OR instr(spec, ?) > 0"
			args = append(args, "`"+prefix)
		}
		if !filter.ExcludeAutonomous {
			// Only repos at their in-flight limit hold their autonomous stories back.
			clause += " OR COALESCE(repo_id, 0) NOT IN (" + strings.TrimSuffix(strings.Repeat("?, ", len(filter.AutonomousFullRepoIDs)), ", ") + ")"
			for _, id := range filter.AutonomousFullRepoIDs {
				args = append(args, id)
			}
		}
		clause += ")"
	}
	if filter.ExcludeBuildingOnHost {
		clause += " AND id NOT IN (SELECT ticket_id FROM build_jobs WHERE kind='commit' AND status IN ('queued','running'))"
	}
	if filter.ExcludeWindowsWaiting {
		clause += " AND work_model NOT LIKE ?"
		args = append(args, "% · awaiting Windows")
	}
	if filter.FilterAccount {
		clause += " AND account IN ('', ?)"
		args = append(args, string(filter.Account))
	}
	if filter.ExcludeArchived {
		clause += " AND archived_at = '' AND NOT (lane = ? AND lane_changed_at <= ?)"
		args = append(args, string(domain.LaneDeployed), formatTime(filter.DeployedCutoff))
	}
	if len(filter.ExcludeIDs) > 0 {
		clause += " AND id NOT IN (" + strings.TrimSuffix(strings.Repeat("?, ", len(filter.ExcludeIDs)), ", ") + ")"
		for _, id := range filter.ExcludeIDs {
			args = append(args, id)
		}
	}
	return clause, args
}

func scopeClause(filter app.TicketFilter) (string, []any) {
	if !filter.IsScoped {
		return "1 = 1", nil
	}
	var parts []string
	var args []any
	if len(filter.RepoIDs) > 0 {
		parts = append(parts, "repo_id IN ("+strings.TrimSuffix(strings.Repeat("?, ", len(filter.RepoIDs)), ", ")+")")
		for _, id := range filter.RepoIDs {
			args = append(args, id)
		}
	}
	if filter.IncludeUnassigned {
		parts = append(parts, "repo_id IS NULL")
	}
	if len(parts) == 0 {
		return "1 = 0", nil
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

// nullableID stores zero, meaning "none", as NULL.
func nullableID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

type scanner interface {
	Scan(dest ...any) error
}

func scanTicket(row scanner) (domain.Ticket, error) {
	var t domain.Ticket
	var kind, lane, stage, holder, expires, created, updated, laneChanged, account, archived string
	var repoID, mergeSequence sql.NullInt64
	err := row.Scan(&t.ID, &repoID, &kind, &t.Title, &t.Body, &t.Spec, &t.Design, &lane, &stage, &t.Rank, &t.PRURL, &t.Branch,
		&t.BlockedReason, &t.SpecRevision, &t.DesignRevision, &t.ApprovedSpecRevision, &t.ApprovedDesignRevision,
		&holder, &expires, &t.CreatedBy, &created, &updated, &laneChanged, &t.IsAutonomous, &t.WorkModel, &t.IsHealthCheck, &mergeSequence, &account, &archived)
	if err != nil {
		return domain.Ticket{}, err
	}
	t.RepoID = repoID.Int64
	t.HealthCheckMergeSequence = mergeSequence.Int64
	t.Kind, t.Lane, t.Stage, t.Account = domain.Kind(kind), domain.Lane(lane), domain.Stage(stage), domain.Account(account)
	if t.Stage.Lane() != t.Lane {
		return domain.Ticket{}, fmt.Errorf("sqlite: ticket %d has stage %q in lane %q", t.ID, stage, lane)
	}
	if t.Lease, err = scanLease(holder, expires); err != nil {
		return domain.Ticket{}, err
	}
	if archived != "" {
		if t.ArchivedAt, err = parseTime(archived); err != nil {
			return domain.Ticket{}, err
		}
	}
	return t, parseTicketTimes(&t, created, updated, laneChanged)
}

func scanLease(holder, expires string) (*domain.Lease, error) {
	if holder == "" {
		return nil, nil
	}
	expiresAt, err := parseTime(expires)
	if err != nil {
		return nil, err
	}
	return &domain.Lease{Holder: holder, ExpiresAt: expiresAt}, nil
}

func parseTicketTimes(t *domain.Ticket, created, updated, laneChanged string) error {
	var err error
	if t.CreatedAt, err = parseTime(created); err != nil {
		return err
	}
	if t.UpdatedAt, err = parseTime(updated); err != nil {
		return err
	}
	t.LaneChangedAt, err = parseTime(laneChanged)
	return err
}

func (r ticketRepo) MergedSinceHealthCheck(ctx context.Context, repoID, afterSequence int64) ([]domain.Ticket, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT `+ticketColumns+` FROM tickets WHERE repo_id = ? AND stage IN ('done', 'deploying', 'deployed') AND is_health_check = 0 AND health_check_merge_sequence > ? ORDER BY health_check_merge_sequence`, repoID, afterSequence)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tickets []domain.Ticket
	for rows.Next() {
		ticket, err := scanTicket(rows)
		if err != nil {
			return nil, err
		}
		tickets = append(tickets, ticket)
	}
	return tickets, rows.Err()
}

func (r ticketRepo) HasOpenHealthCheck(ctx context.Context, repoID int64) (bool, error) {
	var found bool
	err := r.q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM tickets WHERE repo_id = ? AND is_health_check = 1 AND stage NOT IN ('done', 'deploying', 'deployed'))`, repoID).Scan(&found)
	return found, err
}
