package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// signIn gives a user a session and returns the headers their browser sends.
func signIn(t *testing.T, u *User) map[string]string {
	t.Helper()
	if err := CreateSession("s-"+u.Username, u.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	return map[string]string{"Cookie": "session_token=s-" + u.Username, "Origin": "https://boards.example.com"}
}

func madeAgent(t *testing.T, code int, body string) (id string, bearer map[string]string) {
	t.Helper()
	var made struct{ ID, Token string }
	if code != 201 || json.Unmarshal([]byte(body), &made) != nil || made.Token == "" {
		t.Fatalf("making an agent: %d %s", code, body)
	}
	return made.ID, map[string]string{"Authorization": "Bearer " + made.Token}
}

func TestPeopleManageTheirOwnAgents(t *testing.T) {
	srv := testServer(t)
	adminUser, _, err := EnsureAdminUser()
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateTeam("Acme", "ACME1"); err != nil {
		t.Fatal(err)
	}
	aliceUser, _ := CreateUser("alice", "alice@example.com", "x", "#fff", "Acme")
	bobUser, _ := CreateUser("bob", "bob@example.com", "x", "#fff", "Acme")
	alice, bob, admin := signIn(t, aliceUser), signIn(t, bobUser), signIn(t, adminUser)

	want := func(what string, wantCode int, method, path, body string, h map[string]string) string {
		t.Helper()
		code, got := send(t, srv, method, path, body, h)
		if code != wantCode {
			t.Errorf("%s: %d, want %d (%s)", what, code, wantCode, got)
		}
		return got
	}

	// Owner and team in a person's own request are ignored.
	code, body := send(t, srv, "POST", "/api/agents", `{"username":"robo","owner":"bob","team":"Other"}`, alice)
	id, bearer := madeAgent(t, code, body)
	if a, _ := GetUserByID(id); !a.IsAgent || a.AgentOwner != aliceUser.ID || a.Team != "Acme" {
		t.Errorf("agent is %+v", a)
	}
	want("the agent works", 200, "GET", "/api/boards", "", bearer)

	for _, c := range []struct {
		what, method, path, body string
		h                        map[string]string
		want                     int
	}{
		{"name taken", "POST", "/api/agents", `{"username":"bob"}`, alice, 409},
		{"name with a space", "POST", "/api/agents", `{"username":"a b"}`, alice, 400},
		{"reserved name", "POST", "/api/agents", `{"username":"Admin"}`, alice, 400},
		{"no name", "POST", "/api/agents", `{"username":" "}`, alice, 400},
		{"cross-site", "POST", "/api/agents", `{"username":"x"}`, map[string]string{"Cookie": alice["Cookie"], "Origin": "https://evil.example"}, 403},
		{"not signed in", "GET", "/api/agents", "", nil, 401},
		{"an agent makes an agent", "POST", "/api/agents", `{"username":"x"}`, bearer, 403},
		{"an agent replaces its token", "POST", "/api/agents/" + id + "/token", "", bearer, 403},
		{"someone else's token", "POST", "/api/agents/" + id + "/token", "", bob, 404},
		{"someone else revokes", "DELETE", "/api/agents/" + id + "/token", "", bob, 404},
		{"someone else deletes", "DELETE", "/api/agents/" + id, "", bob, 404},
		{"a person isn't an agent", "DELETE", "/api/agents/" + bobUser.ID, "", admin, 404},
		{"a person takes an agent over", "POST", "/api/admin/agents/" + id + "/owner", `{"owner":"bob"}`, bob, 403},
		{"admin sets an agent's password", "POST", "/api/admin/users/" + id + "/password", `{"password":"longenough"}`, admin, 400},
		{"admin moves an owned agent", "POST", "/api/admin/users/" + id + "/team", `{"team":""}`, admin, 400},
	} {
		want(c.what, c.want, c.method, c.path, c.body, c.h)
	}
	if got := want("bob's list", 200, "GET", "/api/agents", "", bob); strings.Contains(got, "robo") {
		t.Errorf("bob sees alice's agent: %s", got)
	}
	if got := want("alice's list", 200, "GET", "/api/agents", "", alice); !strings.Contains(got, "robo") || strings.Contains(got, "trb_") {
		t.Errorf("alice's list: %s", got)
	}
	if got := want("admin's list", 200, "GET", "/api/agents", "", admin); !strings.Contains(got, `"owner":"alice"`) {
		t.Errorf("admin's list: %s", got)
	}

	// A new token replaces the old one.
	code, body = send(t, srv, "POST", "/api/agents/"+id+"/token", "", alice)
	_, newer := madeAgent(t, code, body)
	want("old token", 401, "GET", "/api/boards", "", bearer)
	want("new token", 200, "GET", "/api/boards", "", newer)

	// The owner's team change carries the agent along.
	if err := UpdateUserTeam(aliceUser.ID, ""); err != nil {
		t.Fatal(err)
	}
	if a, _ := GetUserByID(id); a.Team != "" {
		t.Errorf("agent stayed on %q", a.Team)
	}

	// Handing it over: bob can manage it, alice can't, and the token lives on.
	want("admin hands it over", 200, "POST", "/api/admin/agents/"+id+"/owner", `{"owner":"bob"}`, admin)
	want("to a stranger", 400, "POST", "/api/admin/agents/"+id+"/owner", `{"owner":"nobody"}`, admin)
	want("to an agent", 400, "POST", "/api/admin/agents/"+id+"/owner", `{"owner":"robo"}`, admin)
	want("alice no longer", 404, "DELETE", "/api/agents/"+id, "", alice)
	want("token survives", 200, "GET", "/api/boards", "", newer)

	// Its boards block deleting its owner, and go to the owner with it.
	want("agent makes a board", 201, "POST", "/api/boards", `{"name":"B"}`, newer)
	want("owner with an agent's board", 409, "DELETE", "/api/admin/users/"+bobUser.ID, "", admin)
	want("bob deletes it", 200, "DELETE", "/api/agents/"+id, "", bob)
	want("deleted agent's token", 401, "GET", "/api/boards", "", newer)
	if boards, _ := ListUserBoards(bobUser.ID); len(boards) != 1 || boards[0].OwnerID != bobUser.ID {
		t.Errorf("the board didn't go to bob: %v", boards)
	}

	// Nobody's agent: made by the admin, not deletable while it has boards.
	code, body = send(t, srv, "POST", "/api/agents", `{"username":"stray","team":"Acme"}`, admin)
	stray, strayToken := madeAgent(t, code, body)
	want("stray makes a board", 201, "POST", "/api/boards", `{"name":"S"}`, strayToken)
	want("stray has a board", 409, "DELETE", "/api/admin/users/"+stray, "", admin)

	// Deleting a person deletes their agents.
	code, body = send(t, srv, "POST", "/api/agents", `{"username":"second"}`, alice)
	_, second := madeAgent(t, code, body)
	want("admin deletes alice", 200, "DELETE", "/api/admin/users/"+aliceUser.ID, "", admin)
	want("her agent's token", 401, "GET", "/api/boards", "", second)

	for i := range MaxAgentsPerUser + 1 {
		wantCode := 201
		if i == MaxAgentsPerUser {
			wantCode = 400
		}
		want("agent limit", wantCode, "POST", "/api/agents", `{"username":"n`+string(rune('a'+i))+`"}`, bob)
	}
}

func TestTrialAgentsGoWithTheirOwner(t *testing.T) {
	testServer(t)
	trial, _ := CreateUser("trial", "trial@example.com", "x", "#fff", PublicTeam)
	a, _, err := createAgent("trialbot", "", trial, "x")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CreateBoard("B", "", a.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := CleanExpiredTrialUsers(); n != 0 || err != nil {
		t.Fatalf("removed %d too early, %v", n, err)
	}
	if _, err := DB.Exec(`UPDATE users SET created_at = ? WHERE id = ?`, time.Now().Add(-TrialDuration-time.Hour), trial.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := CleanExpiredTrialUsers(); n != 2 || err != nil {
		t.Errorf("removed %d, %v; want the person and the agent", n, err)
	}
}

func TestOldAgentsAreMarked(t *testing.T) {
	testServer(t)
	old, _ := CreateUser("old", "old@agent.invalid", UnusablePasswordHash, "#fff", "")
	posing, _ := CreateUser("posing", "posing@agent.invalid", "a real hash", "#fff", "")
	if err := migrate(); err != nil {
		t.Fatal(err)
	}
	if u, _ := GetUserByID(old.ID); !u.IsAgent {
		t.Error("an agent made before is_agent wasn't marked")
	}
	if u, _ := GetUserByID(posing.ID); u.IsAgent {
		t.Error("an account with a password was marked as an agent")
	}
}
