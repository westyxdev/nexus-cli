// Package devbroker serves a frontend script's Developer WIF session to its dev server, on
// loopback, for the lifetime of one 'westyx dev run'.
package devbroker

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/westyxdev/nexus-cli/internal/devcreds"
)

// Broker is a loopback HTTP server reachable only under its per-run secret path.
type Broker struct {
	listener net.Listener
	server   *http.Server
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
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	secret := base64.RawURLEncoding.EncodeToString(raw)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")

	sessionPath := "/" + secret + "/__westyx/session"
	// One exact route: no path cleaning, no redirect, no 405 - nothing that confirms a route exists.
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != sessionPath || r.URL.RawPath != "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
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
		writeJSON(w, http.StatusOK, session{Endpoint: endpoint, Token: e.Token, ExpiresAt: e.ExpiresAt.UTC().Format(time.RFC3339)})
	})

	b := &Broker{
		listener: listener,
		server: &http.Server{
			Handler:           handler,
			ReadHeaderTimeout: 5 * time.Second,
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

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// URL is the value of WESTYX_DEV_BROKER: http://127.0.0.1:<port>/<secret>.
func (b *Broker) URL() string { return b.url }

// Close stops the server and waits until the listener is released.
func (b *Broker) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := b.server.Shutdown(ctx)
	<-b.done
	if errors.Is(err, context.DeadlineExceeded) {
		return b.server.Close()
	}
	return err
}
