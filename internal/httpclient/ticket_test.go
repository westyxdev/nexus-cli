package httpclient_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/westyxdev/nexus-cli/internal/httpclient"
)

func TestNewTicketAuth_AlwaysMintsFreshTicket(t *testing.T) {
	var calls atomic.Int32
	auth := httpclient.NewTicketAuth(func(_ context.Context) (string, error) {
		n := calls.Add(1)
		return fmt.Sprintf("ticket-%d", n), nil
	}, nil)

	h1, err := auth.AuthHeaders(context.Background())
	if err != nil {
		t.Fatalf("first AuthHeaders: %v", err)
	}
	h2, err := auth.AuthHeaders(context.Background())
	if err != nil {
		t.Fatalf("second AuthHeaders: %v", err)
	}
	if h1.Get("Authorization") != "Bearer ticket-1" {
		t.Errorf("first Authorization = %q", h1.Get("Authorization"))
	}
	if h2.Get("Authorization") != "Bearer ticket-2" {
		t.Errorf("second Authorization = %q", h2.Get("Authorization"))
	}
	if calls.Load() != 2 {
		t.Errorf("calls = %d, want 2", calls.Load())
	}
}

func TestNewTicketAuth_ErrorsOnNilEmptyAndFailure(t *testing.T) {
	if _, err := httpclient.NewTicketAuth(nil, nil).AuthHeaders(context.Background()); err == nil {
		t.Fatal("expected error for nil minter")
	}
	empty := httpclient.NewTicketAuth(func(_ context.Context) (string, error) { return "  ", nil }, nil)
	if _, err := empty.AuthHeaders(context.Background()); err == nil {
		t.Fatal("expected error for empty token")
	}
	boom := errors.New("boom")
	failing := httpclient.NewTicketAuth(func(_ context.Context) (string, error) { return "", boom }, nil)
	if _, err := failing.AuthHeaders(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
}
