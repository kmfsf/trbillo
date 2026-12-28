package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// testServer runs the real routes under a base path on an empty database.
func testServer(t *testing.T) *httptest.Server {
	t.Helper()
	if err := InitDB(":memory:"); err != nil {
		t.Fatal(err)
	}
	BasePath = "/app"
	InitHub()
	go HubInstance.Run()
	srv := httptest.NewServer(routes("/app", t.TempDir(), nil))
	t.Cleanup(func() { srv.Close(); DB.Close(); BasePath = "" })
	return srv
}

// send makes a request the way it would arrive at a public host name, where
// the CSRF check applies.
func send(t *testing.T, srv *httptest.Server, method, path, body string, header map[string]string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+"/app"+path, strings.NewReader(body))
	req.Host = "boards.example.com"
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var b bytes.Buffer
	b.ReadFrom(resp.Body)
	return resp.StatusCode, b.String()
}

func TestTokenRules(t *testing.T) {
	srv := testServer(t)
	admin, _, err := EnsureAdminUser()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := CreateAPIToken(admin, "x"); err != ErrAdminToken {
		t.Errorf("admin was given a token: %v", err)
	}
	if _, err := newAgent("helper", PublicTeam); err == nil {
		t.Error("an agent was put on the team whose accounts expire")
	}
	token, err := newAgent("helper", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newAgent("helper", ""); err == nil {
		t.Error("a second agent took the same name")
	}
	u, _ := GetUserByUsernameOrEmail("helper")
	if err := CreateSession("cookie1", u.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	bearer := map[string]string{"Authorization": "Bearer " + token}
	cookie := map[string]string{"Cookie": "session_token=cookie1"}
	cookieSameSite := map[string]string{"Cookie": "session_token=cookie1", "Origin": "https://boards.example.com"}

	for _, c := range []struct {
		what, method, path, body string
		header                   map[string]string
		want                     int
	}{
		{"token reads", "GET", "/api/boards", "", bearer, 200},
		{"token writes without an Origin", "POST", "/api/boards", `{"name":"B"}`, bearer, 201},
		{"cookie write without an Origin", "POST", "/api/boards", `{"name":"B"}`, cookie, 403},
		{"wrong token", "GET", "/api/boards", "", map[string]string{"Authorization": "Bearer trb_nope"}, 401},
		{"empty token", "GET", "/api/boards", "", map[string]string{"Authorization": "Bearer"}, 401},
		{"wrong token beside a good cookie", "POST", "/api/boards", `{"name":"B"}`,
			map[string]string{"Authorization": "Bearer trb_nope", "Cookie": "session_token=cookie1"}, 401},
		{"token can't list tokens", "GET", "/api/tokens", "", bearer, 403},
		{"token can't make tokens", "POST", "/api/tokens", `{"name":"x"}`, bearer, 403},
		{"token can't use admin routes", "GET", "/api/admin/users", "", bearer, 403},
		{"session makes a token", "POST", "/api/tokens", `{"name":"x"}`, cookieSameSite, 201},
		{"session token needs a name", "POST", "/api/tokens", `{"name":" "}`, cookieSameSite, 400},
		{"cross-site token request", "POST", "/api/tokens", `{"name":"x"}`, cookie, 403},
	} {
		if got, body := send(t, srv, c.method, c.path, c.body, c.header); got != c.want {
			t.Errorf("%s: %d, want %d (%s)", c.what, got, c.want, body)
		}
	}

	if code, body := send(t, srv, "GET", "/api/tokens", "", cookie); code != 200 || strings.Contains(body, token) || strings.Contains(body, hashToken(token)) {
		t.Errorf("token list: %d %s", code, body)
	}
	other, _ := CreateUser("other", "other@example.com", "x", "#fff", "")
	mine, _ := ListAPITokens(u.ID)
	if ok, _ := DeleteAPIToken(mine[0].ID, other.ID); ok {
		t.Error("one user revoked another's token")
	}
	if n, err := revokeTokens("helper"); err != nil || n != 2 {
		t.Errorf("revoked %d, %v", n, err)
	}
	if code, _ := send(t, srv, "GET", "/api/boards", "", bearer); code != 401 {
		t.Errorf("a revoked token still answers %d", code)
	}
}

// tool calls one MCP tool through the protocol and returns its text.
func tool(t *testing.T, c *mcpClient, name string, args map[string]any) (string, bool) {
	t.Helper()
	line, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
	var out bytes.Buffer
	if err := c.serve(bytes.NewReader(line), &out); err != nil {
		t.Fatal(err)
	}
	var r struct {
		Result struct {
			Content []struct{ Text string }
			IsError bool
		}
		Error *rpcError
	}
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || r.Error != nil || len(r.Result.Content) != 1 {
		t.Fatalf("%s: %v %s", name, err, out.String())
	}
	return r.Result.Content[0].Text, r.Result.IsError
}

func TestMCPWorksABoard(t *testing.T) {
	srv := testServer(t)
	token, err := newAgent("helper", "")
	if err != nil {
		t.Fatal(err)
	}
	person, err := CreateUser("alice", "alice@example.com", "x", "#fff", "")
	if err != nil {
		t.Fatal(err)
	}
	c := &mcpClient{base: srv.URL + "/app", token: token, http: srv.Client()}
	must := func(name string, args map[string]any) string {
		t.Helper()
		text, bad := tool(t, c, name, args)
		if bad {
			t.Fatalf("%s: %s", name, text)
		}
		return text
	}
	refuse := func(name string, args map[string]any, want string) {
		t.Helper()
		if text, bad := tool(t, c, name, args); !bad || !strings.Contains(text, want) {
			t.Errorf("%s %v: got %q, want an error with %q", name, args, text, want)
		}
	}

	made := must("create_board", map[string]any{"name": "Launch", "share_with": []string{"alice", "nobody"}})
	if !strings.Contains(made, `"alice"`) || !strings.Contains(made, "not shared with nobody") {
		t.Errorf("create_board: %s", made)
	}
	if boards, _ := ListUserBoards(person.ID); len(boards) != 1 {
		t.Errorf("alice sees %d boards", len(boards))
	}
	must("add_list", map[string]any{"board": "launch", "name": "Blocked"})
	must("rename_list", map[string]any{"board": "Launch", "list": "blocked", "name": "Waiting"})

	var card struct {
		ID, Title, Description, Link string
		DueDate                      string `json:"due_date"`
		Labels, Assignees            []string
		Checklist                    []struct {
			ID, Title string
			Done      bool
		}
		Comments []struct{ By, Text string }
	}
	read := func(text string) {
		t.Helper()
		card.DueDate, card.Description, card.Labels, card.Assignees = "", "", nil, nil
		if err := json.Unmarshal([]byte(text), &card); err != nil {
			t.Fatalf("%v: %s", err, text)
		}
	}
	must("add_card", map[string]any{"board": "Launch", "list": "In Progress", "title": "already here"})
	read(must("add_card", map[string]any{"board": "Launch", "list": "to do", "title": "Ship <it>", "description": "the plan",
		"link": "https://example.com/x", "due_date": "2027-01-15", "labels": []string{"infra"}, "checklist": []string{"one", "two"}}))
	if card.Title != "Ship <it>" || card.DueDate != "2027-01-15" || len(card.Labels) != 1 || len(card.Checklist) != 2 || card.Checklist[1].Title != "two" {
		t.Fatalf("added card: %+v", card)
	}
	id := card.ID

	// A move must leave the rest of the card alone and land at the bottom.
	must("move_card", map[string]any{"card": id, "list": "in progress"})
	task, _ := GetTask(id)
	list, _ := GetList(task.ListID)
	if list.Name != "In Progress" || task.Title != "Ship <it>" || task.Description != "the plan" || task.Link == "" || task.DueDate == nil || task.Position != 1 {
		t.Errorf("after the move: %+v in %s", task, list.Name)
	}

	read(must("edit_card", map[string]any{"card": id, "title": "Shipped", "remove_labels": []string{"infra"}}))
	if card.Title != "Shipped" || card.Description != "the plan" || card.DueDate != "2027-01-15" || len(card.Labels) != 0 {
		t.Errorf("after the edit: %+v", card)
	}
	read(must("edit_card", map[string]any{"card": id, "description": "", "due_date": ""}))
	if card.Description != "" || card.DueDate != "" {
		t.Errorf("not cleared: %+v", card)
	}
	must("comment_on_card", map[string]any{"card": id, "text": "done"})
	must("assign_card", map[string]any{"card": id, "user": "alice"})
	must("check_item", map[string]any{"item": card.Checklist[0].ID})
	read(must("get_card", map[string]any{"card": id}))
	if len(card.Comments) != 1 || card.Comments[0].By != "helper" || len(card.Assignees) != 1 || !card.Checklist[0].Done || card.Checklist[0].Title != "one" || card.Checklist[1].Done {
		t.Errorf("full card: %+v", card)
	}
	if text := must("get_board", map[string]any{"board": "Launch"}); !strings.Contains(text, "1 of 2 done") || !strings.Contains(text, "Waiting") {
		t.Errorf("board: %s", text)
	}
	if text := must("board_activity", map[string]any{"board": "Launch"}); !strings.Contains(text, "helper moved card") {
		t.Errorf("activity: %s", text)
	}

	refuse("move_card", map[string]any{"card": id, "list": "Dnoe"}, `"Done"`)
	refuse("move_card", map[string]any{"card": "", "list": "Done"}, "which card")
	refuse("edit_card", map[string]any{"card": id}, "nothing to change")
	refuse("edit_card", map[string]any{"card": id, "titel": "x"}, "titel")
	refuse("add_card", map[string]any{"board": "Launch", "list": "Done", "title": "x", "due_date": "soon"}, "YYYY-MM-DD")
	refuse("get_board", map[string]any{"board": "Secret"}, "no board")

	// A board that is not shared with the agent stays out of reach.
	theirs, err := CreateBoard("Private", "", person.ID)
	if err != nil {
		t.Fatal(err)
	}
	lists, _ := GetListsByBoard(theirs.ID)
	hidden, _ := CreateTask(lists[0].ID, "secret", "", "", 0)
	refuse("get_card", map[string]any{"card": hidden.ID}, "Access denied")
	refuse("comment_on_card", map[string]any{"card": hidden.ID, "text": "hi"}, "Access denied")
}

func TestMCPProtocol(t *testing.T) {
	c := &mcpClient{}
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":"a","method":"ping"}`,
		``,
		`nonsense`,
		`{"jsonrpc":"2.0","id":3,"method":"nope"}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/list"}`,
	}, "\n")
	var out bytes.Buffer
	if err := c.serve(strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("%d replies: %s", len(lines), out.String())
	}
	for i, want := range []string{`"protocolVersion":"2025-03-26"`, `"id":"a"`, `-32700`, `-32601`, `"move_card"`} {
		if !strings.Contains(lines[i], want) {
			t.Errorf("reply %d: %s", i, lines[i])
		}
	}
	for _, tl := range mcpTools {
		for _, r := range tl.required {
			if _, ok := tl.props[r]; !ok {
				t.Errorf("%s requires %q, which it does not describe", tl.name, r)
			}
		}
	}
}
