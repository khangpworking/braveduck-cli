package store

import (
	"context"
	"database/sql"
)

// GmailConnection is the owner's Gmail OAuth connection for this board.
// TokenEnc is the vault-sealed refresh token; the store never sees
// plaintext, and no query here can return it to a face (the service only
// unseals it for status, refresh and revocation).
type GmailConnection struct {
	TokenEnc    []byte
	Scope       string
	ConnectedAt string
}

// SaveGmailConnection inserts or replaces the one connection row.
func (s *Store) SaveGmailConnection(ctx context.Context, c GmailConnection) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO gmail_connection (id, token_enc, scope, connected_at)
		 VALUES (1, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   token_enc = excluded.token_enc, scope = excluded.scope,
		   connected_at = excluded.connected_at`,
		c.TokenEnc, c.Scope, c.ConnectedAt)
	return err
}

// GetGmailConnection returns the connection, or sql.ErrNoRows.
func (s *Store) GetGmailConnection(ctx context.Context) (GmailConnection, error) {
	var c GmailConnection
	err := s.db.QueryRowContext(ctx,
		`SELECT token_enc, scope, connected_at FROM gmail_connection WHERE id = 1`).
		Scan(&c.TokenEnc, &c.Scope, &c.ConnectedAt)
	return c, err
}

// DeleteGmailConnection removes the connection; deleted reports whether
// there was one.
func (s *Store) DeleteGmailConnection(ctx context.Context) (deleted bool, err error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM gmail_connection WHERE id = 1`)
	if err != nil {
		return false, err
	}
	if err := affectedOne(res); err == sql.ErrNoRows {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return true, nil
}
