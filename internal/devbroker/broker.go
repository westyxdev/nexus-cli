// Package devbroker serves a frontend script's Developer WIF session to its dev server, on
// loopback, for the lifetime of one 'westyx dev run'.
package devbroker

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/westyxdev/nexus-cli/internal/devcreds"
)

// Options configures StartWithOptions.
type Options struct {
	ServiceName    string
	Endpoint       string
	Lookup         func() ([]devcreds.Entry, error)
	Now            func() time.Time
	TunnelUpstream *http.Transport
}

// Broker is a loopback HTTP server reachable only under its per-run secret path.
type Broker struct {
	listener net.Listener
	server   *http.Server
	cancel   context.CancelFunc
	url      string
	done     chan struct{}
}

type session struct {
	Endpoint  string `json:"endpoint"`
	Token     string `json:"token"`
	ExpiresAt string `json:"expires_at"`
}

type failure struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

// Start listens on 127.0.0.1:0. lookup is called on every request, so a re-run of
// 'westyx dev setup' is picked up without restarting.
func Start(serviceName, endpoint string, lookup func() ([]devcreds.Entry, error), now func() time.Time) (*Broker, error) {
	return StartWithOptions(Options{
		ServiceName: serviceName,
		Endpoint:    endpoint,
		Lookup:      lookup,
		Now:         now,
	})
}

const streamUpstreamPath = "/v1/stream"

// StartWithOptions listens on 127.0.0.1:0 and optionally mounts a strictly
// allowlisted /__westyx/api/* reverse proxy backed by TunnelUpstream.
func StartWithOptions(opts Options) (*Broker, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(opts.Endpoint), "/")
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	targetURL, err := parseUpstreamURL(endpoint, opts.TunnelUpstream != nil)
	if err != nil {
		return nil, err
	}

	secret, err := newBrokerSecret()
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}

	handler := newBrokerHandler(opts, endpoint, secret, targetURL, nowFn)
	brokerCtx, brokerCancel := context.WithCancel(context.Background())
	b := &Broker{
		listener: listener,
		cancel:   brokerCancel,
		server: &http.Server{
			Handler:           handler,
			ReadHeaderTimeout: 5 * time.Second,
			BaseContext:       func(net.Listener) context.Context { return brokerCtx },
		},
		url:  "http://" + listener.Addr().String() + "/" + secret,
		done: make(chan struct{}),
	}
	go func() {
		defer close(b.done)
		_ = b.server.Serve(listener)
	}()
	return b, nil
}

func parseUpstreamURL(endpoint string, require bool) (*url.URL, error) {
	if !require {
		return nil, nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("invalid tunnel upstream endpoint %q", endpoint)
	}
	return u, nil
}

func newBrokerSecret() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func newBrokerHandler(opts Options, endpoint, secret string, targetURL *url.URL, nowFn func() time.Time) http.Handler {
	sessionPath := "/" + secret + "/__westyx/session"
	apiPrefix := "/" + secret + "/__westyx/api"
	allowedRoutes := map[string]struct {
		method       string
		upstreamPath string
	}{
		apiPrefix + "/v1/sync":              {method: http.MethodGet, upstreamPath: "/v1/sync"},
		apiPrefix + streamUpstreamPath:      {method: http.MethodGet, upstreamPath: streamUpstreamPath},
		apiPrefix + "/v1/flags/evaluate-ab": {method: http.MethodPost, upstreamPath: "/v1/flags/evaluate-ab"},
	}

	// Exact routes only: no path cleaning, no redirect, no 405 - nothing that confirms a route exists.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawPath != "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Path == sessionPath {
			if r.Method != http.MethodGet {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			serveSession(w, opts.ServiceName, endpoint, opts.TunnelUpstream != nil, opts.Lookup, nowFn)
			return
		}
		if opts.TunnelUpstream != nil {
			if route, ok := allowedRoutes[r.URL.Path]; ok && r.Method == route.method {
				proxyAPIRequest(w, r, targetURL, opts.TunnelUpstream, route.upstreamPath)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	})
}

func serveSession(w http.ResponseWriter, serviceName, endpoint string, tunnelActive bool, lookup func() ([]devcreds.Entry, error), now func() time.Time) {
	entries, err := lookup()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, failure{Error: "developer_credentials_unreadable", Message: err.Error()})
		return
	}
	e, err := devcreds.Usable(entries, endpoint, serviceName, now())
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, failure{
			Error:   "developer_session_expired",
			Message: "run 'westyx dev setup --service=" + serviceName + "'",
		})
		return
	}
	respEndpoint := endpoint
	if tunnelActive {
		// Never expose the 32-byte broker path secret to browser SDK state.
		respEndpoint = "/__westyx/api"
	}
	writeJSON(w, http.StatusOK, session{Endpoint: respEndpoint, Token: e.Token, ExpiresAt: e.ExpiresAt.UTC().Format(time.RFC3339)})
}

func proxyAPIRequest(w http.ResponseWriter, r *http.Request, targetURL *url.URL, transport *http.Transport, upstreamPath string) {
	if origin := r.Header.Get("Origin"); origin != "" && !isLoopbackOrigin(origin) {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return
	}
	rp := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(targetURL)
			// Preserve exact target host so Nexus :8444 SNI/Host guard never returns 421.
			pr.Out.Host = targetURL.Host
			pr.Out.URL.Path = upstreamPath
			pr.Out.URL.RawPath = ""
			pr.Out.Header.Del("Origin")
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Del("Referer")
		},
		ModifyResponse: func(resp *http.Response) error {
			resp.Header.Set("Cache-Control", "no-store")
			resp.Header.Set("Access-Control-Expose-Headers", "ETag, Retry-After")
			if upstreamPath == streamUpstreamPath {
				resp.Header.Set("X-Accel-Buffering", "no")
			}
			return nil
		},
	}
	rp.ServeHTTP(w, r)
}

func isLoopbackOrigin(origin string) bool {
	u, err := url.Parse(strings.TrimSpace(origin))
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	if u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// URL is the value of WESTYX_DEV_BROKER: http://127.0.0.1:<port>/<secret>.
func (b *Broker) URL() string { return b.url }

// Close cancels active request contexts immediately (closing SSE streams),
// stops the server, and waits until the listener is released.
func (b *Broker) Close() error {
	if b.cancel != nil {
		b.cancel()
	}
	// Short grace prevents idle/unstarted keep-alive connections from stalling shutdown for seconds.
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := b.server.Shutdown(ctx)
	if errors.Is(err, context.DeadlineExceeded) {
		err = b.server.Close()
	}
	<-b.done
	return err
}
