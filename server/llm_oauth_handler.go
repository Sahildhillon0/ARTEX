package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/artex/db"
)

const (
	anthropicOAuthSubscriptionAuthURL = "https://claude.com/cai/oauth/authorize"
	anthropicOAuthConsoleAuthURL      = "https://platform.claude.com/oauth/authorize"
	anthropicOAuthRedirectURI        = "https://platform.claude.com/oauth/code/callback"
	anthropicOAuthScopes             = "org:create_api_key user:profile user:inference user:sessions:claude_code user:mcp_servers user:file_upload"
	anthropicOAuthAPIKeyURL          = "https://api.anthropic.com/api/oauth/claude_cli/create_api_key"
)

type anthropicOAuthPending struct {
	Verifier  string
	State     string
	Mode      string
	CreatedAt time.Time
}

var (
	anthropicOAuthMu      sync.Mutex
	anthropicOAuthPendingStore = map[string]anthropicOAuthPending{}
)

func anthropicOAuthRandom(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func anthropicOAuthChallenge(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

func (s *Server) pgAnthropicOAuthStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode string `json:"mode"`
	}
	_ = decode(w, r, &body)
	mode := strings.TrimSpace(body.Mode)
	if mode != "console" {
		mode = "subscription"
	}
	authURLBase := anthropicOAuthSubscriptionAuthURL
	if mode == "console" {
		authURLBase = anthropicOAuthConsoleAuthURL
	}
	verifier := anthropicOAuthRandom(32)
	state := anthropicOAuthRandom(32)
	challenge := anthropicOAuthChallenge(verifier)

	anthropicOAuthMu.Lock()
	for k, v := range anthropicOAuthPendingStore {
		if time.Since(v.CreatedAt) > 15*time.Minute {
			delete(anthropicOAuthPendingStore, k)
		}
	}
	anthropicOAuthPendingStore[state] = anthropicOAuthPending{Verifier: verifier, State: state, Mode: mode, CreatedAt: time.Now()}
	anthropicOAuthMu.Unlock()

	u := fmt.Sprintf("%s?code=true&client_id=%s&response_type=code&redirect_uri=%s&scope=%s&code_challenge=%s&code_challenge_method=S256&state=%s",
		authURLBase,
		url.QueryEscape(anthropicOAuthClientID),
		url.QueryEscape(anthropicOAuthRedirectURI),
		url.QueryEscape(anthropicOAuthScopes),
		url.QueryEscape(challenge),
		url.QueryEscape(state),
	)
	writeJSON(w, 200, map[string]any{"auth_url": u, "state": state, "mode": mode})
}

func (s *Server) pgAnthropicOAuthFinish(w http.ResponseWriter, r *http.Request) {
	var body struct {
		State      string `json:"state"`
		Code       string `json:"code"`
		ProfileID  int64  `json:"profile_id"` // 0 = create new profile
		Name       string `json:"name"`
		Model      string `json:"model"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	code := strings.TrimSpace(body.Code)
	// allow pasted "code#state"
	state := strings.TrimSpace(body.State)
	if parts := strings.SplitN(code, "#", 2); len(parts) == 2 {
		code = strings.TrimSpace(parts[0])
		if state == "" {
			state = strings.TrimSpace(parts[1])
		}
	}
	if code == "" {
		writeErr(w, 400, "paste the authorization code")
		return
	}

	anthropicOAuthMu.Lock()
	pending, ok := anthropicOAuthPendingStore[state]
	if ok {
		delete(anthropicOAuthPendingStore, state)
	}
	anthropicOAuthMu.Unlock()
	if !ok {
		writeErr(w, 400, "unknown or expired sign-in; start again")
		return
	}
	if state != "" && state != pending.State {
		writeErr(w, 400, "state mismatch")
		return
	}

	// Exchange code for tokens
	tokenBody := map[string]string{
		"code":          code,
		"state":         pending.State,
		"grant_type":    "authorization_code",
		"client_id":     anthropicOAuthClientID,
		"redirect_uri":  anthropicOAuthRedirectURI,
		"code_verifier": pending.Verifier,
	}
	tb, _ := json.Marshal(tokenBody)
	req, err := http.NewRequest(http.MethodPost, anthropicOAuthTokenURL, strings.NewReader(string(tb)))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "axios/1.7.9")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		writeErr(w, 400, fmt.Sprintf("token exchange failed: %d %s", resp.StatusCode, string(raw)))
		return
	}
	var tok struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &tok); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if tok.AccessToken == "" {
		writeErr(w, 400, "no access token returned")
		return
	}
	expiry := time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second).UnixMilli()
	if tok.ExpiresIn == 0 {
		expiry = 0
	}

	pg := s.pg(w)
	if pg == nil {
		return
	}

	if pending.Mode == "console" {
		// Exchange the short-lived token for a permanent API key.
		apiReq, _ := http.NewRequest(http.MethodPost, anthropicOAuthAPIKeyURL, strings.NewReader("{}"))
		apiReq.Header.Set("Content-Type", "application/json")
		apiReq.Header.Set("User-Agent", "axios/1.7.9")
		apiReq.Header.Set("Authorization", "Bearer "+tok.AccessToken)
		apiResp, err := http.DefaultClient.Do(apiReq)
		if err != nil {
			writeErr(w, 502, err.Error())
			return
		}
		defer apiResp.Body.Close()
		apiRaw, _ := io.ReadAll(apiResp.Body)
		if apiResp.StatusCode != 200 {
			writeErr(w, 400, fmt.Sprintf("api key creation failed: %d %s", apiResp.StatusCode, string(apiRaw)))
			return
		}
		var kv struct {
			RawKey string `json:"raw_key"`
		}
		_ = json.Unmarshal(apiRaw, &kv)
		if kv.RawKey == "" {
			writeErr(w, 400, "no api key returned")
			return
		}
		// Save as a normal anthropic profile with the created key.
		prof := &db.LLMProfile{
			Name:     firstNonEmpty(body.Name, "Anthropic Console"),
			Format:   "anthropic",
			Model:    firstNonEmpty(body.Model, "claude-opus-4-8"),
			APIKey:   kv.RawKey,
			AuthMode: "api_key",
		}
		id, err := pg.SaveProfile(prof)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		_ = pg.SetProfileAuthMode(r.Context(), id, "api_key")
		writeJSON(w, 200, map[string]any{"profile_id": id, "mode": "console"})
		return
	}

	// Subscription mode: store tokens, create/update profile.
	var profileID int64 = body.ProfileID
	if profileID == 0 {
		prof := &db.LLMProfile{
			Name:     firstNonEmpty(body.Name, "Claude Subscription"),
			Format:   "anthropic",
			Model:    firstNonEmpty(body.Model, "claude-opus-4-8"),
			APIKey:   tok.AccessToken,
			AuthMode: "subscription",
		}
		id, err := pg.SaveProfile(prof)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		profileID = id
	}
	_ = pg.SetProfileAuthMode(r.Context(), profileID, "subscription")
	_ = pg.SaveLLMOAuthToken(r.Context(), &db.LLMOAuthToken{
		ProfileID:    profileID,
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		ExpiresAt:    expiry,
	})
	writeJSON(w, 200, map[string]any{"profile_id": profileID, "mode": "subscription"})
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return strings.TrimSpace(a)
	}
	return b
}
