package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Quinos2003/querylens/internal/config"
)

const testKey = "test-key-0123456789abcdef"

func testServer(t *testing.T, keys []string) *httptest.Server {
	t.Helper()
	cfg := config.Config{APIKeys: keys, RateLimitPerMin: 60, RateLimitBurst: 3}
	mcp := sdk.NewServer(&sdk.Implementation{Name: "t", Version: "0"}, nil)
	s := httptest.NewServer(newHTTPServer(cfg, mcp).Handler)
	t.Cleanup(s.Close)
	return s
}

func initialize(t *testing.T, url, key, body string) *http.Response {
	t.Helper()
	if body == "" {
		body = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`
	}
	req, _ := http.NewRequest("POST", url+"/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func TestHealthzIsOpen(t *testing.T) {
	s := testServer(t, []string{testKey})
	resp, err := http.Get(s.URL + "/healthz")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("healthz: %v %v", resp, err)
	}
}

func TestMCPNeedsKey(t *testing.T) {
	s := testServer(t, []string{testKey})
	if resp := initialize(t, s.URL, "", ""); resp.StatusCode != 401 {
		t.Fatalf("no key: %d", resp.StatusCode)
	}
	if resp := initialize(t, s.URL, "wrong-key-0123456789abcdef", ""); resp.StatusCode != 401 {
		t.Fatalf("wrong key: %d", resp.StatusCode)
	}
	if resp := initialize(t, s.URL, testKey, ""); resp.StatusCode != 200 {
		t.Fatalf("valid key: %d", resp.StatusCode)
	}
}

func TestMCPRateLimited(t *testing.T) {
	s := testServer(t, []string{testKey})
	var last int
	for range 5 {
		last = initialize(t, s.URL, testKey, "").StatusCode
	}
	if last != 429 {
		t.Fatalf("after burst: %d", last)
	}
}

func TestMCPRejectsHugeBody(t *testing.T) {
	s := testServer(t, []string{testKey})
	huge := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"x":"` + strings.Repeat("a", maxBodyBytes) + `"}}`
	if resp := initialize(t, s.URL, testKey, huge); resp.StatusCode < 400 {
		t.Fatalf("oversized body accepted: %d", resp.StatusCode)
	}
}

func TestLoopbackWithoutKeysIsOpen(t *testing.T) {
	s := testServer(t, nil)
	if resp := initialize(t, s.URL, "", ""); resp.StatusCode != 200 {
		t.Fatalf("keyless local server: %d", resp.StatusCode)
	}
}
