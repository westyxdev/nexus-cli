package ciwif

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func mapLookup(m map[string]string) EnvLookup {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func TestDetectOIDCToken_EnvAndFileAndGitHub(t *testing.T) {
	ctx := context.Background()

	// 1. Explicit WESTYX_OIDC_TOKEN
	tok, src, err := DetectOIDCToken(ctx, nil, "", mapLookup(map[string]string{
		"WESTYX_OIDC_TOKEN": "jwt-from-env",
	}))
	if err != nil || tok != "jwt-from-env" || src != "WESTYX_OIDC_TOKEN" {
		t.Fatalf("unexpected env detect: tok=%q src=%q err=%v", tok, src, err)
	}

	// 2. Token file
	tmp := filepath.Join(t.TempDir(), "oidc.jwt")
	if err := os.WriteFile(tmp, []byte("jwt-from-file\n"), 0600); err != nil {
		t.Fatal(err)
	}
	tok, src, err = DetectOIDCToken(ctx, nil, "", mapLookup(map[string]string{
		"WESTYX_OIDC_TOKEN_FILE": tmp,
	}))
	if err != nil || tok != "jwt-from-file" || src != "WESTYX_OIDC_TOKEN_FILE" {
		t.Fatalf("unexpected file detect: tok=%q src=%q err=%v", tok, src, err)
	}

	// 3. GitHub Actions OIDC request endpoint
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer req-tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.URL.Query().Get("audience") != "westyx-nexus" {
			http.Error(w, "bad aud", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"value": "gh-oidc-jwt"})
	}))
	defer gh.Close()

	tok, src, err = DetectOIDCToken(ctx, gh.Client(), "", mapLookup(map[string]string{
		"ACTIONS_ID_TOKEN_REQUEST_URL":   gh.URL + "/id?api-version=2.0",
		"ACTIONS_ID_TOKEN_REQUEST_TOKEN": "req-tok",
	}))
	if err != nil || tok != "gh-oidc-jwt" || src != "github_actions" {
		t.Fatalf("unexpected github detect: tok=%q src=%q err=%v", tok, src, err)
	}

	// 4. CircleCI
	tok, src, err = DetectOIDCToken(ctx, nil, "", mapLookup(map[string]string{
		"CIRCLE_OIDC_TOKEN_V2": "circle-jwt",
	}))
	if err != nil || tok != "circle-jwt" || src != "CIRCLE_OIDC_TOKEN_V2" {
		t.Fatalf("unexpected circle detect: tok=%q src=%q err=%v", tok, src, err)
	}

	// 5. Bitbucket
	tok, src, err = DetectOIDCToken(ctx, nil, "", mapLookup(map[string]string{
		"BITBUCKET_STEP_OIDC_TOKEN": "bb-jwt",
	}))
	if err != nil || tok != "bb-jwt" || src != "BITBUCKET_STEP_OIDC_TOKEN" {
		t.Fatalf("unexpected bitbucket detect: tok=%q src=%q err=%v", tok, src, err)
	}
}

func TestExchangeAndServiceClient(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/auth/token-exchange":
			_ = json.NewEncoder(w).Encode(ExchangeResult{
				SessionToken: "nexus-sess-jwt",
				TokenType:    "Bearer",
				ExpiresIn:    3600,
				ServiceKind:  "backend",
				WIFProvider:  "oidc",
				Scope:        "write",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/configs":
			if r.Header.Get("Authorization") != "Bearer nexus-sess-jwt" {
				http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{{"key": "LOG_LEVEL"}})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/configs/LOG_LEVEL":
			_ = json.NewEncoder(w).Encode(map[string]any{"key": "LOG_LEVEL", "value": "info"})
		case r.Method == http.MethodPut && r.URL.Path == "/v1/configs/DEPLOY_VERSION":
			_ = json.NewEncoder(w).Encode(map[string]any{"key": "DEPLOY_VERSION"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	res, err := ExchangeToken(ctx, srv.Client(), srv.URL, "upstream-oidc-jwt")
	if err != nil {
		t.Fatalf("exchange failed: %v", err)
	}
	if res.SessionToken != "nexus-sess-jwt" || res.Scope != "write" {
		t.Fatalf("unexpected exchange result: %+v", res)
	}

	sc := NewServiceClient(srv.URL, res, srv.Client())
	list, err := sc.ListResources(ctx, "wif-service", "configs")
	if err != nil || len(list) != 1 || list[0].Key != "LOG_LEVEL" || list[0].Value != "info" {
		t.Fatalf("unexpected configs list: %+v err=%v", list, err)
	}
	if err := sc.UpdateConfig(ctx, "wif-service", "DEPLOY_VERSION", "2026.12.10"); err != nil {
		t.Fatalf("update config failed: %v", err)
	}
}

func TestServiceClient_ListSecretsEnvelope(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/secrets":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"secrets": []map[string]any{
					{"key": "DB_PASS", "source": "service"},
					{"key": "UMB_SEC", "source": "umbrella:u1"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/secrets/DB_PASS":
			_ = json.NewEncoder(w).Encode(map[string]any{"key": "DB_PASS", "value": "s1"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/secrets/UMB_SEC":
			_ = json.NewEncoder(w).Encode(map[string]any{"key": "UMB_SEC", "value": "s2"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sc := NewServiceClient(srv.URL, ExchangeResult{SessionToken: "tok", ServiceKind: "backend", WIFProvider: "oidc", Scope: "read"}, srv.Client())
	list, err := sc.ListResources(ctx, "wif-service", "secrets")
	if err != nil {
		t.Fatalf("ListResources secrets failed: %v", err)
	}
	if len(list) != 2 || list[0].Key != "DB_PASS" || list[0].Value != "s1" || list[1].Key != "UMB_SEC" || list[1].Value != "s2" {
		t.Fatalf("unexpected secrets list: %+v", list)
	}
}
