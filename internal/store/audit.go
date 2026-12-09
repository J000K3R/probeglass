package store

import (
	"context"
	"database/sql"
	"strings"
	"sync/atomic"
	"time"
)

// Audit outcomes.
const (
	AuditOK     = "ok"     // it happened
	AuditFailed = "failed" // a wrong password, an invalid code, a request that failed
	AuditDenied = "denied" // refused: a lockout, a missing role, a read-only key
)

// AuditEntry is one line of the audit log.
type AuditEntry struct {
	ID      int64     `json:"id"`
	At      time.Time `json:"at"`
	Actor   string    `json:"actor"`
	UserID  *int64    `json:"user_id,omitempty"`
	Action  string    `json:"action"`
	Target  string    `json:"target,omitempty"`
	Outcome string    `json:"outcome"`
	Client  string    `json:"client,omitempty"`
	Detail  string    `json:"detail,omitempty"`
}

// AuditFilter narrows AuditLog.
type AuditFilter struct {
	Before  int64  // only entries with a smaller id; 0 = from the newest
	Limit   int    // 1–500, default 100
	Outcome string // "" = all
	Query   string // substring of actor, action, target or client
	Since   time.Time
}

// Audit log retention: whatever is older than this, or beyond this many rows,
// is removed as new entries arrive.
const (
	AuditKeep    = 180 * 24 * time.Hour
	AuditMaxRows = 50000
)

// auditWrites counts inserts, so that pruning runs now and then rather than
// on every write.
var auditWrites atomic.Int64

// AddAudit writes one entry. Its time is now, whatever the entry says.
func (s *Store) AddAudit(ctx context.Context, e AuditEntry) error {
	clip := func(v string, n int) string {
		if len(v) > n {
			return v[:n]
		}
		return v
	}
	var uid any
	if e.UserID != nil {
		uid = *e.UserID
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO audit_log (at, actor, user_id, action, target, outcome, client, detail)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		time.Now().UTC().Format(time.RFC3339Nano), clip(e.Actor, 128), uid,
		clip(e.Action, 128), clip(e.Target, 256), e.Outcome, clip(e.Client, 64), clip(e.Detail, 512))
	if err != nil {
		return err
	}
	if auditWrites.Add(1)%200 == 1 {
		return s.PruneAudit(ctx, time.Now())
	}
	return nil
}

// PruneAudit removes entries older than AuditKeep and keeps at most
// AuditMaxRows.
func (s *Store) PruneAudit(ctx context.Context, now time.Time) error {
	cutoff := now.Add(-AuditKeep).UTC().Format(time.RFC3339Nano)
	if _, err := s.db.ExecContext(ctx, `DELETE FROM audit_log WHERE at < ?`, cutoff); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		DELETE FROM audit_log WHERE id <= (
			SELECT id FROM audit_log ORDER BY id DESC LIMIT 1 OFFSET ?)`, AuditMaxRows)
	return err
}

// AuditLog returns entries, newest first.
func (s *Store) AuditLog(ctx context.Context, f AuditFilter) ([]AuditEntry, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	var where []string
	var args []any
	if f.Before > 0 {
		where = append(where, "id < ?")
		args = append(args, f.Before)
	}
	if f.Outcome != "" {
		where = append(where, "outcome = ?")
		args = append(args, f.Outcome)
	}
	if !f.Since.IsZero() {
		where = append(where, "at >= ?")
		args = append(args, f.Since.UTC().Format(time.RFC3339Nano))
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(strings.ToLower(q)) + "%"
		where = append(where, `(lower(actor) LIKE ? ESCAPE '\' OR lower(action) LIKE ? ESCAPE '\'
			OR lower(target) LIKE ? ESCAPE '\' OR lower(client) LIKE ? ESCAPE '\')`)
		args = append(args, like, like, like, like)
	}
	query := `SELECT id, at, actor, user_id, action, target, outcome, client, detail FROM audit_log`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY id DESC LIMIT ?"
	args = append(args, f.Limit)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		var at string
		var uid sql.NullInt64
		if err := rows.Scan(&e.ID, &at, &e.Actor, &uid, &e.Action, &e.Target, &e.Outcome, &e.Client, &e.Detail); err != nil {
			return nil, err
		}
		e.At, _ = time.Parse(time.RFC3339Nano, at)
		if uid.Valid {
			v := uid.Int64
			e.UserID = &v
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// AuditCount counts entries since a time with the given outcome and actions
// ("" for any), for the security check.
func (s *Store) AuditCount(ctx context.Context, since time.Time, outcome string, actions ...string) (int, error) {
	query := `SELECT COUNT(*) FROM audit_log WHERE at >= ?`
	args := []any{since.UTC().Format(time.RFC3339Nano)}
	if outcome != "" {
		query += " AND outcome = ?"
		args = append(args, outcome)
	}
	if len(actions) > 0 {
		query += " AND action IN (" + strings.TrimSuffix(strings.Repeat("?,", len(actions)), ",") + ")"
		for _, a := range actions {
			args = append(args, a)
		}
	}
	var n int
	err := s.db.QueryRowContext(ctx, query, args...).Scan(&n)
	return n, err
}
