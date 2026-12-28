-- Claude subscription (OAuth) auth mode for LLM profiles.
ALTER TABLE llm_profiles ADD COLUMN IF NOT EXISTS auth_mode TEXT NOT NULL DEFAULT 'api_key'
    CHECK (auth_mode IN ('api_key','subscription'));

CREATE TABLE IF NOT EXISTS llm_oauth_tokens (
    profile_id   BIGINT PRIMARY KEY REFERENCES llm_profiles(id) ON DELETE CASCADE,
    access_token TEXT,
    refresh_token TEXT,
    expires_at   BIGINT NOT NULL DEFAULT 0,
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
