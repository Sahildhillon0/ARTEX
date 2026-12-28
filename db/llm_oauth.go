package db

import (
	"context"
	"database/sql"
)

type LLMOAuthToken struct {
	ProfileID    int64
	AccessToken  string
	RefreshToken string
	ExpiresAt    int64 // unix milliseconds
}

func (d *DB) SetProfileAuthMode(ctx context.Context, id int64, mode string) error {
	if mode == "" {
		mode = "api_key"
	}
	_, err := d.ExecContext(ctx, `UPDATE llm_profiles SET auth_mode=$1 WHERE id=$2`, mode, id)
	return err
}

func (d *DB) GetLLMOAuthToken(ctx context.Context, profileID int64) (*LLMOAuthToken, error) {
	row := d.QueryRowContext(ctx, `SELECT access_token, refresh_token, expires_at FROM llm_oauth_tokens WHERE profile_id=$1`, profileID)
	var t LLMOAuthToken
	t.ProfileID = profileID
	var access, refresh sql.NullString
	var expires sql.NullInt64
	if err := row.Scan(&access, &refresh, &expires); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	t.AccessToken = access.String
	t.RefreshToken = refresh.String
	t.ExpiresAt = expires.Int64
	return &t, nil
}

func (d *DB) SaveLLMOAuthToken(ctx context.Context, t *LLMOAuthToken) error {
	_, err := d.ExecContext(ctx, `INSERT INTO llm_oauth_tokens(profile_id, access_token, refresh_token, expires_at, updated_at)
VALUES ($1,$2,$3,$4,now())
ON CONFLICT (profile_id) DO UPDATE SET access_token=$2, refresh_token=$3, expires_at=$4, updated_at=now()`,
		t.ProfileID, t.AccessToken, t.RefreshToken, t.ExpiresAt)
	return err
}

func (d *DB) DeleteLLMOAuthToken(ctx context.Context, profileID int64) error {
	_, err := d.ExecContext(ctx, `DELETE FROM llm_oauth_tokens WHERE profile_id=$1`, profileID)
	return err
}

// ProfileAuthMode returns the auth mode for a profile ("api_key" or "subscription").
func (d *DB) ProfileAuthMode(ctx context.Context, profileID int64) (string, error) {
	var mode string
	err := d.QueryRowContext(ctx, `SELECT COALESCE(auth_mode,'api_key') FROM llm_profiles WHERE id=$1`, profileID).Scan(&mode)
	if err != nil {
		return "api_key", err
	}
	return mode, nil
}

