package auth_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/westyxdev/nexus-cli/internal/auth"
	"github.com/westyxdev/nexus-cli/internal/endpoint"
)

// Revoke speaks RFC 7009 to Keycloak's revocation endpoint with the CLI's own
// client id, naming the token as a refresh token.
func TestRevoke_SendsTheRefreshTokenToTheRevocationEndpoint(t *testing.T) {
	var gotPath, gotToken, gotHint, gotClient string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		gotPath, gotToken, gotHint, gotClient = r.URL.Path, r.PostForm.Get("token"), r.PostForm.Get("token_type_hint"), r.PostForm.Get("client_id")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	ep := endpoint.Config{KeycloakIssuer: srv.URL + "/realms/westyx", OAuthClientID: "nexus-api"}

	if err := auth.Revoke(context.Background(), srv.Client(), ep, "offline-refresh"); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if gotPath != "/realms/westyx/protocol/openid-connect/revoke" {
		t.Errorf("path = %q", gotPath)
	}
	if gotToken != "offline-refresh" || gotHint != "refresh_token" || gotClient != "nexus-api" {
		t.Errorf("form = token %q, hint %q, client %q", gotToken, gotHint, gotClient)
	}
}

func TestRevoke_ANon200IsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()
	ep := endpoint.Config{KeycloakIssuer: srv.URL, OAuthClientID: "nexus-api"}
	if err := auth.Revoke(context.Background(), srv.Client(), ep, "t"); err == nil {
		t.Fatal("a refused revocation must be reported, not treated as success")
	}
}
