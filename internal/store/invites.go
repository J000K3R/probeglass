package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
)

// ErrInviteInvalid is a token that is unknown, spent or expired. The three are not
// told apart to the person holding the link: "this link no longer works" is the
// whole story for them, and telling an attacker which tokens once existed is not.
var ErrInviteInvalid = errors.New("this invitation link is not valid any more")

// MaxInviteTTL bounds how long a link stays open. A link is a credential sent
// through a chat or a mail, and one that works for months is one that turns up
// again where nobody expected it.
const MaxInviteTTL = 30 * 24 * time.Hour

// CreateInvite makes a one-time link for an account with role, valid for ttl, and
// returns the token, which exists nowhere else afterwards.
func (s *Store) CreateInvite(ctx context.Context, role model.Role, note, createdBy string, ttl time.Duration) (model.Invite, string, error) {
	if !role.Valid() {
		return model.Invite{}, "", errors.New("unknown role")
	}
	if ttl <= 0 || ttl > MaxInviteTTL {
		return model.Invite{}, "", errors.New("an invitation is valid for at most 30 days")
	}
	note = strings.TrimSpace(note)
	if len([]rune(note)) > 64 {
		return model.Invite{}, "", errors.New("the note is longer than 64 characters")
	}
	raw, err := NewToken(24)
	if err != nil {
		return model.Invite{}, "", err
	}
	token := model.InviteTokenPrefix + raw
	now := time.Now().UTC()
	inv := model.Invite{Role: role, Note: note, CreatedBy: createdBy, CreatedAt: now, ExpiresAt: now.Add(ttl)}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO invites (digest, role, note, created_by, created_at, expires_at)
		VALUES (?,?,?,?,?,?)`,
		ReadKeyDigest(token), string(role), note, createdBy, fmtTime(now), fmtTime(inv.ExpiresAt))
	if err != nil {
		return model.Invite{}, "", err
	}
	if inv.ID, err = res.LastInsertId(); err != nil {
		return model.Invite{}, "", err
	}
	return inv, token, nil
}

const inviteColumns = `id, role, note, created_by, created_at, expires_at,
	COALESCE(used_at, ''), COALESCE(used_by, '')`

func scanInvite(sc rowScanner) (model.Invite, error) {
	var (
		inv                    model.Invite
		role, created, expires string
		usedAt                 string
	)
	if err := sc.Scan(&inv.ID, &role, &inv.Note, &inv.CreatedBy, &created, &expires, &usedAt, &inv.UsedBy); err != nil {
		return inv, err
	}
	inv.Role = model.Role(role)
	inv.CreatedAt = parseTime(created)
	inv.ExpiresAt = parseTime(expires)
	if usedAt != "" {
		if t := parseTime(usedAt); !t.IsZero() {
			inv.UsedAt = &t
		}
	}
	return inv, nil
}

// Invites lists the invitations, newest first. Spent and expired ones stay for a
// week so the list can say what became of them, then they are swept away.
func (s *Store) Invites(ctx context.Context) ([]model.Invite, error) {
	cutoff := fmtTime(time.Now().UTC().Add(-7 * 24 * time.Hour))
	if _, err := s.db.ExecContext(ctx, `
		DELETE FROM invites
		WHERE (used_at IS NOT NULL AND used_at < ?) OR (used_at IS NULL AND expires_at < ?)`,
		cutoff, cutoff); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+inviteColumns+` FROM invites ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Invite{}
	for rows.Next() {
		inv, err := scanInvite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

// InviteByToken returns the invitation a token opens, if it is still open.
func (s *Store) InviteByToken(ctx context.Context, token string) (model.Invite, error) {
	return inviteByToken(ctx, s.db, token, time.Now().UTC())
}

func inviteByToken(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, token string, now time.Time) (model.Invite, error) {
	if !strings.HasPrefix(token, model.InviteTokenPrefix) {
		return model.Invite{}, ErrInviteInvalid
	}
	inv, err := scanInvite(q.QueryRowContext(ctx,
		`SELECT `+inviteColumns+` FROM invites WHERE digest = ?`, ReadKeyDigest(token)))
	if errors.Is(err, sql.ErrNoRows) {
		return model.Invite{}, ErrInviteInvalid
	}
	if err != nil {
		return model.Invite{}, err
	}
	if inv.UsedAt != nil || !now.Before(inv.ExpiresAt) {
		return model.Invite{}, ErrInviteInvalid
	}
	return inv, nil
}

// AcceptInvite spends the token and creates the account in one transaction, so a
// link clicked twice at once yields one account and one refusal. The role comes
// from the invitation, never from the caller.
func (s *Store) AcceptInvite(ctx context.Context, token string, u *model.User) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		now := time.Now().UTC()
		inv, err := inviteByToken(ctx, tx, token, now)
		if err != nil {
			return err
		}
		u.Role = inv.Role
		if err := insertUser(ctx, tx, u, now); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx,
			`UPDATE invites SET used_at = ?, used_by = ? WHERE id = ? AND used_at IS NULL`,
			fmtTime(now), u.Username, inv.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrInviteInvalid
		}
		return nil
	})
}

// DeleteInvite withdraws an invitation; its link stops working at once.
func (s *Store) DeleteInvite(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM invites WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
