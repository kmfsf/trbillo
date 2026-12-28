package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthz(t *testing.T) {
	srv := testServer(t) // under /app
	resp, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Errorf("healthy: %d", resp.StatusCode)
	}
	DB.Close()
	resp, err = http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 503 {
		t.Errorf("without a database: %d", resp.StatusCode)
	}
}

func TestClientIP(t *testing.T) {
	defer func() { clientIPHeader = "" }()
	for _, c := range []struct{ setting, peer, header, want string }{
		{"", "10.0.0.9:1", "203.0.113.5", "10.0.0.9"},
		{"X-Real-IP", "10.0.0.9:1", "203.0.113.5", "203.0.113.5"},
		{"X-Real-IP", "10.0.0.9:1", "", "10.0.0.9"},
	} {
		clientIPHeader = c.setting
		r := httptest.NewRequest("POST", "/", nil)
		r.RemoteAddr = c.peer
		r.Header.Set("X-Real-IP", c.header)
		if got := getClientIP(r); got != c.want {
			t.Errorf("%+v: got %q", c, got)
		}
	}
}

func TestPublicCodeIsForNewDatabases(t *testing.T) {
	t.Setenv("PUBLIC_CODE", "sesame")
	testServer(t)
	if team, _ := GetTeamNameByCode("SESAME"); team != PublicTeam {
		t.Error("PUBLIC_CODE was not used")
	}
	t.Setenv("PUBLIC_CODE", "other")
	if err := migrate(); err != nil {
		t.Fatal(err)
	}
	if team, _ := GetTeamNameByCode("SESAME"); team != PublicTeam {
		t.Error("a restart changed the code")
	}
}
