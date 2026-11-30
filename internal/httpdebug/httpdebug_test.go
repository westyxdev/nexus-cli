package httpdebug_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/westyxdev/nexus-cli/internal/httpdebug"
)

// TestTransport_LeaksNoCredential sends one request carrying every credential
// the CLI can attach at once - the bearer token, the API key, a key query
// parameter, an OIDC token in the body - and a response carrying a session
// token, then asserts none of them reaches the trace.
func TestTransport_LeaksNoCredential(t *testing.T) {
	const (
		bearer     = "eyJhbGciOiJSUzI1NiJ9.super-secret-access-token"
		apiKey     = "wxs_live_0123456789abcdef"
		queryKey   = "wxs_query_key_should_never_print"
		oidcToken  = "oidc-token-should-never-print"
		sessionTok = "session-token-should-never-print"
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"session_token": sessionTok}) //nolint:errcheck
	}))
	defer srv.Close()

	var trace bytes.Buffer
	client := &http.Client{Transport: &httpdebug.Transport{Out: &trace}}

	body := strings.NewReader(`{"oidc_token":"` + oidcToken + `","provider":"developer"}`)
	req, err := http.NewRequest(http.MethodPost,
		srv.URL+"/v1/auth/token-exchange?key="+queryKey+"&project_id=p-1", body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("X-Nexus-API-Key", apiKey)

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	resp.Body.Close() //nolint:errcheck

	got := trace.String()
	for name, secret := range map[string]string{
		"Authorization":   bearer,
		"X-Nexus-API-Key": apiKey,
		"key query param": queryKey,
		"oidc_token body": oidcToken,
		"session_token":   sessionTok,
	} {
		if strings.Contains(got, secret) {
			t.Errorf("the trace leaked the %s:\n%s", name, got)
		}
	}

	// It still has to be useful: the method, the path, a safe parameter and
	// the status are what make a report like the CLI one cheap to write.
	for _, want := range []string{http.MethodPost, "/v1/auth/token-exchange", "project_id=p-1", "200 OK"} {
		if !strings.Contains(got, want) {
			t.Errorf("trace does not mention %q:\n%s", want, got)
		}
	}
}

func TestRedactURL_RedactsUnknownParamsAndUserinfo(t *testing.T) {
	cases := []struct{ in, want string }{
		{"https://api.westyx.dev/v1/admin/services?project_id=p-1&env=develop",
			"https://api.westyx.dev/v1/admin/services?env=develop&project_id=p-1"},
		{"https://api.westyx.dev/callback?code=auth-code-123&state=xyz",
			"https://api.westyx.dev/callback?code=REDACTED&state=REDACTED"},
		{"https://user:pass@api.westyx.dev/v1/admin/tenants",
			"https://api.westyx.dev/v1/admin/tenants"},
	}
	for _, c := range cases {
		u, err := url.Parse(c.in)
		if err != nil {
			t.Fatal(err)
		}
		if got := httpdebug.RedactURL(u); got != c.want {
			t.Errorf("RedactURL(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestEnabled_FlagOrEnvVar(t *testing.T) {
	t.Setenv("WESTYX_DEBUG", "")
	if httpdebug.Enabled(false) {
		t.Error("off by default")
	}
	if !httpdebug.Enabled(true) {
		t.Error("the --debug flag must enable it")
	}
	t.Setenv("WESTYX_DEBUG", "1")
	if !httpdebug.Enabled(false) {
		t.Error("WESTYX_DEBUG must enable it without the flag")
	}
}

func TestTransport_TracesTransportError(t *testing.T) {
	var trace bytes.Buffer
	client := &http.Client{Transport: &httpdebug.Transport{Out: &trace}}
	if _, err := client.Get("http://127.0.0.1:1/nowhere"); err == nil {
		t.Fatal("expected a transport error")
	}
	if !strings.Contains(trace.String(), "/nowhere") {
		t.Errorf("a failed request must still be traced:\n%s", trace.String())
	}
}
