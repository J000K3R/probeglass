package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/j000k3r/probeglass/internal/model"
)

// ErrReadKeyExists is a second key with a name already in use. Names are what
// tells the keys apart in the list, so two "Home Assistant" rows would defeat the
// point of naming them.
var ErrReadKeyExists = errors.New("a read-only key with this name already exists")

// ErrReadKeyName is a name that cannot be used: empty, or too long.
var ErrReadKeyName = errors.New("a read-only key needs a name of at most 64 characters")

// readKeyTouchEvery is how stale last_used_at may become. A display that polls
// every five seconds would otherwise write to the database every five seconds
// for a figure nobody needs to the second.
const readKeyTouchEvery = time.Minute

// ReadKeyDigest is how a read-only key is stored and looked up.
func ReadKeyDigest(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// CreateReadKey makes a new read-only key and returns it with the secret, which
// is the only time the secret exists anywhere but in the caller's hands.
func (s *Store) CreateReadKey(ctx context.Context, name, createdBy string) (model.ReadKey, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 64 {
		return model.ReadKey{}, "", ErrReadKeyName
	}
	token, err := NewToken(24)
	if err != nil {
		return model.ReadKey{}, "", err
	}
	secret := model.ReadKeyPrefix + token
	now := time.Now().UTC()
	k := model.ReadKey{Name: name, Hint: secret[len(secret)-4:], CreatedBy: createdBy, CreatedAt: now}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO read_keys (name, digest, hint, created_by, created_at)
		VALUES (?,?,?,?,?)`,
		k.Name, ReadKeyDigest(secret), k.Hint, k.CreatedBy, fmtTime(now))
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed: read_keys.name") {
			return model.ReadKey{}, "", fmt.Errorf("%w (%q)", ErrReadKeyExists, name)
		}
		return model.ReadKey{}, "", err
	}
	if k.ID, err = res.LastInsertId(); err != nil {
		return model.ReadKey{}, "", err
	}
	return k, secret, nil
}

// ReadKeys lists every read-only key, newest first, without any secret.
func (s *Store) ReadKeys(ctx context.Context) ([]model.ReadKey, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, hint, created_by, created_at, last_used_at
		FROM read_keys ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.ReadKey{}
	for rows.Next() {
		k, err := scanReadKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// ReadKeyBySecret finds the key a request presented. A key that is not there is
// ErrNotFound, which the caller treats as no credential at all.
//
// The lookup is by digest, and a digest is a fixed-length string compared by the
// database's index, so how long the comparison takes says nothing about how much
// of a guess was right.
func (s *Store) ReadKeyBySecret(ctx context.Context, secret string) (model.ReadKey, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, hint, created_by, created_at, last_used_at
		FROM read_keys WHERE digest = ?`, ReadKeyDigest(secret))
	k, err := scanReadKey(row)
	if errors.Is(err, sql.ErrNoRows) {
		return model.ReadKey{}, ErrNotFound
	}
	return k, err
}

// TouchReadKey records that a key was just used, unless it already was within
// the last minute.
func (s *Store) TouchReadKey(ctx context.Context, k model.ReadKey, now time.Time) error {
	if k.LastUsedAt != nil && now.Sub(*k.LastUsedAt) < readKeyTouchEvery {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `UPDATE read_keys SET last_used_at = ? WHERE id = ?`,
		fmtTime(now.UTC()), k.ID)
	return err
}

// DeleteReadKey revokes a key. The next request that presents it is refused.
func (s *Store) DeleteReadKey(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM read_keys WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func scanReadKey(r rowScanner) (model.ReadKey, error) {
	var (
		k        model.ReadKey
		created  string
		lastUsed sql.NullString
	)
	if err := r.Scan(&k.ID, &k.Name, &k.Hint, &k.CreatedBy, &created, &lastUsed); err != nil {
		return model.ReadKey{}, err
	}
	k.CreatedAt = parseTime(created)
	k.LastUsedAt = parseTimePtr(lastUsed)
	return k, nil
}
