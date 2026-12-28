package main

import (
	"strings"
	"testing"
)

func TestMCPOverHTTP(t *testing.T) {
	srv := testServer(t)
	alice, _ := CreateUser("alice", "alice@example.com", "x", "#fff", "")
	cookie := signIn(t, alice)
	_, token, err := createAgent("robo", "", alice, "x")
	if err != nil {
		t.Fatal(err)
	}
	bearer := map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json", "Accept": "application/json, text/event-stream"}
	call := func(name, args string) string {
		return `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}`
	}
	for _, c := range []struct {
		what, method, body string
		header             map[string]string
		code               int
		want               string
	}{
		{"hello", "POST", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`, bearer, 200, `"protocolVersion":"2025-06-18"`},
		{"notification", "POST", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, bearer, 202, ""},
		{"tools", "POST", `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, bearer, 200, `"move_card"`},
		{"makes a shared board", "POST", call("create_board", `{"name":"Plans","share_with":["alice"]}`), bearer, 200, `"isError":false`},
		{"adds a card", "POST", call("add_card", `{"board":"Plans","list":"To Do","title":"Ship it"}`), bearer, 200, `"isError":false`},
		{"reads it back", "POST", call("get_board", `{"board":"plans"}`), bearer, 200, "Ship it"},
		{"a refusal reaches the agent", "POST", call("share_board", `{"board":"Plans","user":"nobody"}`), bearer, 200, `"isError":true`},
		{"no token", "POST", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil, 401, "token"},
		{"wrong token", "POST", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, map[string]string{"Authorization": "Bearer trb_nope"}, 401, ""},
		{"a browser's cookie", "POST", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, cookie, 401, ""},
		{"no stream to open", "GET", "", bearer, 405, ""},
		{"too large", "POST", `{"x":"` + strings.Repeat("a", maxMCPBody) + `"}`, bearer, 413, ""},
	} {
		code, body := send(t, srv, c.method, "/mcp", c.body, c.header)
		if code != c.code || !strings.Contains(body, c.want) {
			t.Errorf("%s: %d %.300s", c.what, code, body)
		}
	}
	boards, _ := ListUserBoards(alice.ID)
	if len(boards) != 1 || boards[0].Name != "Plans" {
		t.Errorf("alice sees %v", boards)
	}
}
