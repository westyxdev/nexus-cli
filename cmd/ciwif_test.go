package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/westyxdev/nexus-cli/internal/ciwif"
	"github.com/westyxdev/nexus-cli/internal/clierror"
)

func TestApplyTrustPolicyPresetAndPermissionScope(t *testing.T) {
	opts := TrustPolicyCreateOpts{Preset: "github", Subject: "repo:acme/api:environment:production"}
	if err := applyTrustPolicyPreset(&opts); err != nil {
		t.Fatalf("unexpected preset error: %v", err)
	}
	if opts.Provider != "oidc" || opts.IssuerURL != "https://token.actions.githubusercontent.com" || opts.Audience != "westyx-nexus" {
		t.Fatalf("unexpected github preset result: %+v", opts)
	}

	if err := validatePermissionScope("read"); err != nil {
		t.Fatalf("expected read valid: %v", err)
	}
	if err := validatePermissionScope("write"); err != nil {
		t.Fatalf("expected write valid: %v", err)
	}
	if err := validatePermissionScope("admin"); err == nil {
		t.Fatal("expected invalid permission scope error")
	}
}

func TestRenderWIFTokenOutput(t *testing.T) {
	res := ciwif.ExchangeResult{
		SessionToken: "sess-123",
		TokenType:    "Bearer",
		ExpiresIn:    3600,
		WIFProvider:  "oidc",
		Scope:        "read",
	}

	var plain bytes.Buffer
	if err := renderWIFTokenOutput(&plain, "plain", res); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(plain.String()) != "sess-123" {
		t.Fatalf("unexpected plain output: %q", plain.String())
	}

	var jbuf bytes.Buffer
	if err := renderWIFTokenOutput(&jbuf, "json", res); err != nil {
		t.Fatal(err)
	}
	var decoded ciwif.ExchangeResult
	if err := json.Unmarshal(jbuf.Bytes(), &decoded); err != nil || decoded.SessionToken != "sess-123" {
		t.Fatalf("unexpected json output: %q err=%v", jbuf.String(), err)
	}
}

func TestCIWIF_SingleKeyGetAndDeleteVersionGuardAndAuthExitCode(t *testing.T) {
	listCalled := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/secrets":
			listCalled = true
			http.Error(w, "should not list", http.StatusInternalServerError)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/secrets/DB_PASS":
			_ = json.NewEncoder(w).Encode(map[string]any{"key": "DB_PASS", "value": "s3cr3t"})
		case r.Method == http.MethodPut && r.URL.Path == "/v1/configs/DEPLOY_VERSION":
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "insufficient_key_scope"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sc := ciwif.NewServiceClient(srv.URL, ciwif.ExchangeResult{
		SessionToken: "tok",
		ServiceKind:  "backend",
		WIFProvider:  "oidc",
		Scope:        "read",
	}, srv.Client())

	var out bytes.Buffer
	env := &Env{ProjectID: "wif-project", Format: "plain", Out: &out, Err: &bytes.Buffer{}}
	if err := RunResourceGet(context.Background(), env, sc, secretKind, "DB_PASS", "", ""); err != nil {
		t.Fatalf("single-key secret get failed: %v", err)
	}
	if listCalled {
		t.Fatal("RunResourceGet should use single-key GET, not ListResources")
	}
	if strings.TrimSpace(out.String()) != "s3cr3t" {
		t.Fatalf("unexpected secret value: %q", out.String())
	}

	// Delete with --version must fail with usage error (exit 2), never silently delete all versions.
	v := 2
	if err := sc.DeleteSecret(context.Background(), "wif-service", "DB_PASS", &v); err == nil || clierror.ExitCode(err) != 2 {
		t.Fatalf("expected usage error (exit 2) for --version delete in WIF mode, got: %v", err)
	}

	// Read-only WIF write returns ErrAuth (exit 3) with clear read-only message.
	err := RunResourceSet(context.Background(), env, sc, configKind, ResourceSetArgs{Key: "DEPLOY_VERSION", Value: "1.0"})
	if err == nil || clierror.ExitCode(err) != 3 || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("expected auth error (exit 3) mentioning read-only, got: %v (exit=%d)", err, clierror.ExitCode(err))
	}

	// Non-loopback http:// URL must be rejected.
	if _, err := ciwif.ValidateServiceURL("http://api.westyx.dev"); err == nil {
		t.Fatal("expected error for non-loopback http:// service URL")
	}
	var unused error
	_ = errors.Is(err, unused)
}
