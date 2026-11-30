// Package httpdebug traces HTTP calls for --debug without ever printing a
// credential.
package httpdebug

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
)

// Redacted replaces any query value not known to be safe. It is URL-safe on
// purpose: a percent-encoded placeholder makes the trace harder to read.
const Redacted = "REDACTED"

// safeQueryParams is an allow-list, not a deny-list: a parameter nobody has
// classified is redacted, so adding a credential-bearing one cannot leak it.
var safeQueryParams = map[string]bool{
	"env":        true,
	"project_id": true,
	"tenant_id":  true,
}

// Enabled reports whether tracing is on: the --debug flag, or WESTYX_DEBUG set
// to any non-empty value so CI can turn it on without changing a command.
func Enabled(flag bool) bool {
	return flag || os.Getenv("WESTYX_DEBUG") != ""
}

// Transport logs the method, the redacted URL and the response status of every
// request. Headers and bodies are never read, which is what makes the
// Authorization header, an API key and an OIDC token unleakable here rather
// than merely filtered.
type Transport struct {
	Inner http.RoundTripper
	Out   io.Writer

	mu sync.Mutex
}

func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.log("→ " + req.Method + " " + RedactURL(req.URL))
	resp, err := t.inner().RoundTrip(req)
	if err != nil {
		t.log("← " + req.Method + " " + RedactURL(req.URL) + ": " + err.Error())
		return resp, err
	}
	t.log("← " + resp.Status + " " + req.Method + " " + RedactURL(req.URL))
	return resp, nil
}

func (t *Transport) inner() http.RoundTripper {
	if t.Inner == nil {
		return http.DefaultTransport
	}
	return t.Inner
}

func (t *Transport) log(line string) {
	if t.Out == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	io.WriteString(t.Out, line+"\n") //nolint:errcheck
}

// RedactURL renders u with every unrecognised query value replaced, and with
// any userinfo dropped.
func RedactURL(u *url.URL) string {
	if u == nil {
		return ""
	}
	clean := *u
	clean.User = nil
	if clean.RawQuery == "" {
		return clean.String()
	}
	q := clean.Query()
	for name, values := range q {
		if safeQueryParams[strings.ToLower(name)] {
			continue
		}
		for i := range values {
			values[i] = Redacted
		}
	}
	clean.RawQuery = q.Encode()
	return clean.String()
}
