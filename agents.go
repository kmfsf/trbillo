package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
)

// An agent is an account for a program. It has no usable password, so it can
// only be reached with a token. People make their own from the app: such an
// agent belongs to its maker, is always on the maker's team, and goes when
// the maker goes. Agents made by the admin or on the command line may belong
// to nobody. The admin can manage every agent.

// MaxAgentsPerUser limits how many agents one person can make.
const MaxAgentsPerUser = 10

// AgentRow is an agent as its owner and the admin see it.
type AgentRow struct {
	ID          string     `json:"id"`
	Username    string     `json:"username"`
	Owner       string     `json:"owner"` // username, or "" when it belongs to nobody
	CreatedAt   time.Time  `json:"created_at"`
	BoardsOwned int        `json:"boards_owned"`
	Tokens      int        `json:"tokens"`
	LastUsedAt  *time.Time `json:"last_used_at"`
}

// agentError is a refusal whose text is meant for the person asking.
type agentError struct {
	status int
	msg    string
}

func (e agentError) Error() string { return e.msg }

// createAgent makes an agent and its first token. With an owner, team is
// ignored: the agent joins the owner's.
func createAgent(username, team string, owner *User, tokenName string) (*User, string, error) {
	bad := func(format string, a ...any) error {
		return agentError{http.StatusBadRequest, fmt.Sprintf(format, a...)}
	}
	username = strings.TrimSpace(username)
	if username == "" {
		return nil, "", bad("The agent needs a name")
	}
	if len(username) > MaxUsernameLen {
		return nil, "", bad("The name must be %d characters or less", MaxUsernameLen)
	}
	if strings.ContainsFunc(username, func(r rune) bool { return r == '@' || unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return nil, "", bad("The name can't contain spaces or @")
	}
	if strings.EqualFold(username, AdminUsername) {
		return nil, "", bad("This username is reserved")
	}
	ownerID := ""
	if owner != nil {
		if err := canOwnAgents(owner); err != nil {
			return nil, "", err
		}
		ownerID, team = owner.ID, owner.Team
	} else if team == PublicTeam {
		return nil, "", bad("PUBLIC accounts are deleted after 30 days; name another team, or none")
	} else if team != "" {
		ok, err := TeamExists(team)
		if err != nil {
			return nil, "", err
		}
		if !ok {
			return nil, "", bad("There is no team named %q", team)
		}
	}
	if _, err := GetUserByUsernameOrEmail(username); err == nil {
		return nil, "", agentError{http.StatusConflict, fmt.Sprintf("The name %q is already taken", username)}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, "", err
	}
	u := &User{
		ID:           uuid.New().String(),
		Username:     username,
		Email:        username + "@agent.invalid",
		PasswordHash: UnusablePasswordHash,
		AvatarColor:  pickAvatarColor(),
		Team:         team,
		IsAgent:      true,
		AgentOwner:   ownerID,
		CreatedAt:    time.Now(),
	}
	if err := insertUser(u); err != nil {
		return nil, "", err
	}
	token, _, err := CreateAPIToken(u, tokenName)
	return u, token, err
}

// canOwnAgents refuses the admin, who takes no part in boards, and agents,
// which must not be able to make more of themselves.
func canOwnAgents(u *User) error {
	if u.Username == AdminUsername || u.IsAgent {
		return agentError{http.StatusBadRequest, fmt.Sprintf("%s can't have agents", u.Username)}
	}
	return nil
}

// ListAgents returns one person's agents, or every agent for "".
func ListAgents(ownerID string) ([]*AgentRow, error) {
	rows, err := DB.Query(`SELECT a.id, a.username, COALESCE(o.username, ''), a.created_at,
	                              (SELECT COUNT(*) FROM boards b WHERE b.owner_id = a.id),
	                              (SELECT COUNT(*) FROM api_tokens t WHERE t.user_id = a.id)
	                       FROM users a LEFT JOIN users o ON o.id = a.agent_owner
	                       WHERE a.is_agent = 1 AND (? = '' OR a.agent_owner = ?)
	                       ORDER BY a.username COLLATE NOCASE`, ownerID, ownerID)
	if err != nil {
		return nil, err
	}
	agents := []*AgentRow{}
	for rows.Next() {
		a := &AgentRow{}
		if err := rows.Scan(&a.ID, &a.Username, &a.Owner, &a.CreatedAt, &a.BoardsOwned, &a.Tokens); err != nil {
			rows.Close()
			return nil, err
		}
		agents = append(agents, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, a := range agents {
		tokens, err := ListAPITokens(a.ID)
		if err != nil {
			return nil, err
		}
		for _, t := range tokens {
			if t.LastUsedAt != nil && (a.LastUsedAt == nil || t.LastUsedAt.After(*a.LastUsedAt)) {
				a.LastUsedAt = t.LastUsedAt
			}
		}
	}
	return agents, nil
}

// ReplaceAgentToken gives an agent a new token and revokes the others. The
// new one is made first, so a failure never leaves the agent without any.
func ReplaceAgentToken(agent *User) (string, error) {
	token, rec, err := CreateAPIToken(agent, "app")
	if err != nil {
		return "", err
	}
	_, err = DB.Exec(`DELETE FROM api_tokens WHERE user_id = ? AND id <> ?`, agent.ID, rec.ID)
	return token, err
}

// SetAgentOwner hands an agent to a person, along with their team, or to
// nobody (nil), which leaves its team alone.
func SetAgentOwner(agent, owner *User) error {
	if owner == nil {
		if agent.Team == PublicTeam {
			return agentError{http.StatusBadRequest, "An agent of a trial account can't be left without an owner"}
		}
		_, err := DB.Exec(`UPDATE users SET agent_owner = '' WHERE id = ? AND is_agent = 1`, agent.ID)
		return err
	}
	if err := canOwnAgents(owner); err != nil {
		return err
	}
	_, err := DB.Exec(`UPDATE users SET agent_owner = ?, team = ? WHERE id = ? AND is_agent = 1`, owner.ID, owner.Team, agent.ID)
	return err
}

// DeleteAgent removes an agent. Its boards go to its owner; one that belongs
// to nobody can't be deleted while it has boards.
func DeleteAgent(agent *User) error {
	rows, err := DB.Query(`SELECT id FROM boards WHERE owner_id = ?`, agent.ID)
	if err != nil {
		return err
	}
	var boards []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		boards = append(boards, id)
	}
	rows.Close()
	if len(boards) > 0 && agent.AgentOwner == "" {
		return agentError{http.StatusConflict, fmt.Sprintf("%s owns %d board(s). Reassign or delete those boards first.", agent.Username, len(boards))}
	}
	for _, id := range boards {
		if err := UpdateBoardOwner(id, agent.AgentOwner); err != nil {
			return err
		}
	}
	return DeleteUser(agent.ID)
}

// --- HANDLERS ---

func writeAgentError(w http.ResponseWriter, err error, what string) {
	var refusal agentError
	if errors.As(err, &refusal) {
		writeError(w, refusal.status, refusal.msg)
		return
	}
	log.Printf("Agents: %s: %v", what, err)
	writeError(w, http.StatusInternalServerError, "Failed to "+what)
}

// agentFor returns the agent a request names, if the caller may manage it:
// its owner and the admin. Anyone else learns only that it isn't there.
func agentFor(w http.ResponseWriter, r *http.Request) *User {
	me := getUserID(r)
	a, err := GetUserByID(r.PathValue("id"))
	if err != nil || !a.IsAgent || (a.AgentOwner != me && !isAdminUserID(me)) {
		writeError(w, http.StatusNotFound, "Agent not found")
		return nil
	}
	return a
}

func writeAgentToken(w http.ResponseWriter, status int, agent *User, token string) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, status, map[string]string{"id": agent.ID, "username": agent.Username, "token": token})
}

func ListAgentsHandler(w http.ResponseWriter, r *http.Request) {
	owner := getUserID(r)
	if isAdminUserID(owner) {
		owner = ""
	}
	agents, err := ListAgents(owner)
	if err != nil {
		writeAgentError(w, err, "list agents")
		return
	}
	writeJSON(w, http.StatusOK, agents)
}

// CreateAgentHandler makes an agent for the caller. The admin instead says
// whose it is (owner, a username), or which team it joins if nobody's.
func CreateAgentHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Owner    string `json:"owner"`
		Team     string `json:"team"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	me := getUserID(r)
	var owner *User
	var err error
	if isAdminUserID(me) {
		owner, err = namedOwner(req.Owner)
	} else {
		owner, err = GetUserByID(me)
		if err == nil {
			var mine []*AgentRow
			mine, err = ListAgents(me)
			if err == nil && len(mine) >= MaxAgentsPerUser {
				err = agentError{http.StatusBadRequest, fmt.Sprintf("You can have %d agents; delete one first", MaxAgentsPerUser)}
			}
		}
	}
	if err != nil {
		writeAgentError(w, err, "create agent")
		return
	}
	agent, token, err := createAgent(req.Username, strings.TrimSpace(req.Team), owner, "app")
	if err != nil {
		writeAgentError(w, err, "create agent")
		return
	}
	writeAgentToken(w, http.StatusCreated, agent, token)
}

// namedOwner looks up the person an admin typed; "" is nobody.
func namedOwner(name string) (*User, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil
	}
	u, err := GetUserByUsernameOrEmail(name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, agentError{http.StatusBadRequest, fmt.Sprintf("There is no user named %q", name)}
	}
	return u, err
}

func ReplaceAgentTokenHandler(w http.ResponseWriter, r *http.Request) {
	agent := agentFor(w, r)
	if agent == nil {
		return
	}
	token, err := ReplaceAgentToken(agent)
	if err != nil {
		writeAgentError(w, err, "replace the token")
		return
	}
	writeAgentToken(w, http.StatusCreated, agent, token)
}

func RevokeAgentTokensHandler(w http.ResponseWriter, r *http.Request) {
	agent := agentFor(w, r)
	if agent == nil {
		return
	}
	if _, err := DeleteUserTokens(agent.ID); err != nil {
		writeAgentError(w, err, "revoke the token")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "Token revoked"})
}

func DeleteAgentHandler(w http.ResponseWriter, r *http.Request) {
	agent := agentFor(w, r)
	if agent == nil {
		return
	}
	if err := DeleteAgent(agent); err != nil {
		writeAgentError(w, err, "delete agent")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "Agent deleted"})
}

// AdminSetAgentOwnerHandler changes whose an agent is.
func AdminSetAgentOwnerHandler(w http.ResponseWriter, r *http.Request) {
	agent := agentFor(w, r)
	if agent == nil {
		return
	}
	var req struct {
		Owner string `json:"owner"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	owner, err := namedOwner(req.Owner)
	if err == nil {
		err = SetAgentOwner(agent, owner)
	}
	if err != nil {
		writeAgentError(w, err, "change the owner")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "Owner changed"})
}
