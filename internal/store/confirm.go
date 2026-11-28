package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Confirmation is the match of a movie that Plex confirmed for the IDs in
// its paths: the GUID of the match and the sorted path IDs.
type Confirmation struct {
	GUID string
	IDs  []string
}

// Equal reports whether c confirms the match guid for the path IDs ids, which
// must be sorted.
func (c Confirmation) Equal(guid string, ids []string) bool {
	return c.GUID != "" && c.GUID == guid && slices.Equal(c.IDs, ids)
}

// SaveConfirmation saves the confirmation of the movie key in section. It
// replaces an older confirmation of the movie. A missing library is a no-op.
func (s *Store) SaveConfirmation(ctx context.Context, server, section, key string, c Confirmation, at time.Time) error {
	return saveConfirmation(ctx, s.db, server, section, key, c, at)
}

// saveConfirmation upserts the confirmation c of the movie key with q, a
// database or a transaction.
func saveConfirmation(ctx context.Context, q stmtRunner, server, section, key string, c Confirmation, at time.Time) error {
	ids := slices.Clone(c.IDs)
	slices.Sort(ids)
	_, err := q.ExecContext(ctx, `INSERT INTO match_confirmation (server, section, rating_key, guid, path_ids, at)
		SELECT ?, ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM library WHERE server = ? AND section = ?)
		ON CONFLICT (server, rating_key) DO UPDATE SET
		section = excluded.section, guid = excluded.guid, path_ids = excluded.path_ids, at = excluded.at`,
		server, section, key, c.GUID, strings.Join(ids, "\n"), at.Unix(), server, section)
	if err != nil {
		return fmt.Errorf("save confirmation: %w", err)
	}
	return nil
}

// Confirmations returns the confirmations of the movies of a library by
// rating key.
func (s *Store) Confirmations(ctx context.Context, server, section string) (map[string]Confirmation, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT rating_key, guid, path_ids FROM match_confirmation
		WHERE server = ? AND section = ?`, server, section)
	if err != nil {
		return nil, fmt.Errorf("read confirmations: %w", err)
	}
	defer rows.Close()
	out := map[string]Confirmation{}
	for rows.Next() {
		var key, guid, ids string
		if err := rows.Scan(&key, &guid, &ids); err != nil {
			return nil, fmt.Errorf("scan confirmation: %w", err)
		}
		out[key] = Confirmation{GUID: guid, IDs: splitIDs(ids)}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read confirmations: %w", err)
	}
	return out, nil
}

// Confirmation returns the confirmation of one movie. A movie without one
// gets the zero Confirmation.
func (s *Store) Confirmation(ctx context.Context, server, key string) (Confirmation, error) {
	var guid, ids string
	err := s.db.QueryRowContext(ctx, `SELECT guid, path_ids FROM match_confirmation
		WHERE server = ? AND rating_key = ?`, server, key).Scan(&guid, &ids)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return Confirmation{}, nil
	case err != nil:
		return Confirmation{}, fmt.Errorf("read confirmation: %w", err)
	}
	return Confirmation{GUID: guid, IDs: splitIDs(ids)}, nil
}

func splitIDs(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}
