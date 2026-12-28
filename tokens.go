package main

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

// API tokens let a program act as a user without that user's password: a
// script, or an agent working through `trbillo mcp`. A request carries one as
// "Authorization: Bearer trb_...". A token can do what its user can do on
// boards, but it cannot manage tokens, and the admin account cannot have one.
// Only a hash is stored, so a token can be shown once and never again.

const (
	tokenPrefix      = "trb_"
	MaxTokenNameLen  = 60
	MaxTokensPerUser = 20
)

// ErrAdminToken is returned for any attempt to give the admin account a token.
var ErrAdminToken = errors.New("the admin account cannot have API tokens")

type APIToken struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Hint       string     `json:"hint"` // last characters, to tell tokens apart
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// CreateAPIToken makes a token for a user and returns it with its record.
// This is the only time the token itself is available.
func CreateAPIToken(u *User, name string) (string, *APIToken, error) {
	if u.Username == AdminUsername {
		return "", nil, ErrAdminToken
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	token := tokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	t := &APIToken{
		ID:        uuid.New().String(),
		Name:      name,
		Hint:      token[len(token)-4:],
		CreatedAt: time.Now(),
	}
	_, err := DB.Exec(`INSERT INTO api_tokens (id, user_id, name, token_hash, hint, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		t.ID, u.ID, t.Name, hashToken(token), t.Hint, t.CreatedAt)
	if err != nil {
		return "", nil, err
	}
	return token, t, nil
}

// UserIDForToken returns the user a token belongs to, or sql.ErrNoRows. It
// notes the use, at most once a minute so reads stay cheap.
func UserIDForToken(token string) (string, error) {
	var id, userID string
	var last sql.NullTime
	err := DB.QueryRow(`SELECT id, user_id, last_used_at FROM api_tokens WHERE token_hash = ?`, hashToken(token)).
		Scan(&id, &userID, &last)
	if err != nil {
		return "", err
	}
	if now := time.Now(); !last.Valid || now.Sub(last.Time) > time.Minute {
		if _, err := DB.Exec(`UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, now, id); err != nil {
			log.Printf("Warning: noting API token use failed: %v", err)
		}
	}
	return userID, nil
}

func ListAPITokens(userID string) ([]*APIToken, error) {
	rows, err := DB.Query(`SELECT id, name, hint, created_at, last_used_at FROM api_tokens WHERE user_id = ? ORDER BY created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tokens := []*APIToken{}
	for rows.Next() {
		t := &APIToken{}
		var last sql.NullTime
		if err := rows.Scan(&t.ID, &t.Name, &t.Hint, &t.CreatedAt, &last); err != nil {
			return nil, err
		}
		if last.Valid {
			t.LastUsedAt = &last.Time
		}
		tokens = append(tokens, t)
	}
	return tokens, rows.Err()
}

// DeleteAPIToken revokes one of a user's own tokens.
func DeleteAPIToken(id, userID string) (bool, error) {
	res, err := DB.Exec(`DELETE FROM api_tokens WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DeleteUserTokens revokes all of a user's tokens and says how many there were.
func DeleteUserTokens(userID string) (int64, error) {
	res, err := DB.Exec(`DELETE FROM api_tokens WHERE user_id = ?`, userID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// --- REQUESTS ---

// bearerToken returns the token in the Authorization header. The second
// result says whether the header names the Bearer scheme at all: such a
// request is authenticated by its token alone, never by a cookie that came
// along with it, which is what makes it safe to skip the CSRF check. A page on
// another site cannot set this header without the server's consent.
func bearerToken(r *http.Request) (string, bool) {
	scheme, value, _ := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	return strings.TrimSpace(value), true
}

// requireSession refuses API tokens: a leaked token must not be able to mint
// more of them.
func requireSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := bearerToken(r); ok {
			writeError(w, http.StatusForbidden, "API tokens cannot be used here; sign in instead")
			return
		}
		next.ServeHTTP(w, r)
	}
}

func ListTokensHandler(w http.ResponseWriter, r *http.Request) {
	tokens, err := ListAPITokens(getUserID(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to list API tokens")
		return
	}
	writeJSON(w, http.StatusOK, tokens)
}

func CreateTokenHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "Token name is required")
		return
	}
	if len(req.Name) > MaxTokenNameLen {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("Token name must be %d characters or less", MaxTokenNameLen))
		return
	}
	u, err := GetUserByID(getUserID(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to look up user")
		return
	}
	existing, err := ListAPITokens(u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to list API tokens")
		return
	}
	if len(existing) >= MaxTokensPerUser {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("An account can have %d API tokens; revoke one first", MaxTokensPerUser))
		return
	}
	token, rec, err := CreateAPIToken(u, req.Name)
	if errors.Is(err, ErrAdminToken) {
		writeError(w, http.StatusForbidden, "The admin account cannot have API tokens")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to create API token")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, struct {
		*APIToken
		Token string `json:"token"`
	}{rec, token})
}

func DeleteTokenHandler(w http.ResponseWriter, r *http.Request) {
	ok, err := DeleteAPIToken(r.PathValue("id"), getUserID(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to revoke API token")
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "Token not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "Token revoked"})
}

// --- COMMAND LINE ---

// newAgent implements -new-agent: an account for a program. It has no usable
// password, so it can only be reached with the token this returns.
func newAgent(username, team string) (string, error) {
	username = strings.TrimSpace(username)
	if username == "" || len(username) > MaxUsernameLen || strings.ContainsAny(username, " @") {
		return "", fmt.Errorf("%q is not a usable username", username)
	}
	if strings.EqualFold(username, AdminUsername) {
		return "", ErrAdminToken
	}
	if team == PublicTeam {
		return "", errors.New("PUBLIC accounts are deleted after 30 days; name another team, or none")
	}
	if team != "" {
		ok, err := TeamExists(team)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", fmt.Errorf("no team named %q", team)
		}
	}
	if _, err := GetUserByUsernameOrEmail(username); err == nil {
		return "", fmt.Errorf("%q already exists; use -new-token to give it another token", username)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	u, err := CreateUser(username, username+"@agent.invalid", UnusablePasswordHash, pickAvatarColor(), team)
	if err != nil {
		return "", err
	}
	token, _, err := CreateAPIToken(u, "command line")
	return token, err
}

// newToken implements -new-token: another token for an account that exists.
func newToken(identifier string) (string, error) {
	u, err := GetUserByUsernameOrEmail(identifier)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("no user with username or email %q", identifier)
	}
	if err != nil {
		return "", err
	}
	token, _, err := CreateAPIToken(u, "command line")
	return token, err
}

// revokeTokens implements -revoke-tokens.
func revokeTokens(identifier string) (int64, error) {
	u, err := GetUserByUsernameOrEmail(identifier)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("no user with username or email %q", identifier)
	}
	if err != nil {
		return 0, err
	}
	return DeleteUserTokens(u.ID)
}
