package nexusread

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/wxfile"
)

type fakeAPI struct {
	resources map[string][]api.Resource
	err       error            // returned for every service when set
	failFor   map[string]error // returned only for the named service
	calls     []string
}

func (f *fakeAPI) ListAllResources(_ context.Context, serviceID string) ([]api.Resource, error) {
	f.calls = append(f.calls, serviceID)
	if f.err != nil {
		return nil, f.err
	}
	if err, ok := f.failFor[serviceID]; ok {
		return nil, err
	}
	return f.resources[serviceID], nil
}

// cachedFile is a parsed .wx with one service "payments" (id s-1) and a cached
// config APP_ENV=development.
func cachedFile() wxfile.File {
	return wxfile.File{
		Services: []wxfile.Service{{Name: "payments", ID: "s-1", Type: "backend"}},
		Resources: []wxfile.Resource{
			{Kind: wxfile.Config, Key: "APP_ENV", Service: "payments", Value: "development"},
		},
	}
}

func hasEntry(rs []wxfile.Resource, key, value string) bool {
	for _, r := range rs {
		if r.Key == key && r.Value == value {
			return true
		}
	}
	return false
}

func TestResolve_OnlineSuccess_ReturnsFreshFromAPI(t *testing.T) {
	api := &fakeAPI{resources: map[string][]api.Resource{
		"s-1": {{Kind: "config", Key: "APP_ENV", Value: "production"}},
	}}

	got, src, err := Resolve(context.Background(), cachedFile(), api, time.Second)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if src != SourceOnline {
		t.Errorf("source = %v, want SourceOnline", src)
	}
	if !hasEntry(got, "APP_ENV", "production") {
		t.Errorf("expected fresh APP_ENV=production, got: %v", got)
	}
}

func TestResolve_NilAPI_ReturnsCachedSilently(t *testing.T) {
	got, src, err := Resolve(context.Background(), cachedFile(), nil, time.Second)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if src != SourceCached {
		t.Errorf("source = %v, want SourceCached", src)
	}
	if !hasEntry(got, "APP_ENV", "development") {
		t.Errorf("expected cached APP_ENV=development, got: %v", got)
	}
}

func TestResolve_OneServiceFails_FallsBackAtomically(t *testing.T) {
	wx := wxfile.File{
		Services: []wxfile.Service{
			{Name: "payments", ID: "s-1", Type: "backend"},
			{Name: "web", ID: "s-2", Type: "frontend"},
		},
		Resources: []wxfile.Resource{
			{Kind: wxfile.Config, Key: "APP_ENV", Service: "payments", Value: "development"},
		},
	}
	// s-1 fetch would succeed with a fresh value; s-2 fails. The fresh s-1
	// value must NOT leak into the result - the whole read falls back to cache.
	api := &fakeAPI{
		resources: map[string][]api.Resource{
			"s-1": {{Kind: "config", Key: "APP_ENV", Value: "production"}},
		},
		failFor: map[string]error{"s-2": errors.New("connection refused")},
	}

	got, src, err := Resolve(context.Background(), wx, api, time.Second)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if src != SourceCached {
		t.Errorf("source = %v, want SourceCached", src)
	}
	if hasEntry(got, "APP_ENV", "production") {
		t.Errorf("fresh value leaked across atomic fallback, got: %v", got)
	}
	if !hasEntry(got, "APP_ENV", "development") {
		t.Errorf("expected cached APP_ENV=development, got: %v", got)
	}
}

func TestResolve_AuthError_IsFatal(t *testing.T) {
	api := &fakeAPI{err: clierror.ErrAuth("credentials expired")}

	_, _, err := Resolve(context.Background(), cachedFile(), api, time.Second)
	if err == nil {
		t.Fatal("expected auth error to be fatal, got nil")
	}
	var cliErr *clierror.CLIError
	if !errors.As(err, &cliErr) || cliErr.Code != 3 {
		t.Errorf("expected exit 3 (auth error), got: %v", err)
	}
	if !strings.Contains(err.Error(), "dev setup") {
		t.Errorf("error should point at 'dev setup', got: %v", err)
	}
}

func TestResolve_NetworkError_FallsBackToCached(t *testing.T) {
	api := &fakeAPI{err: errors.New("connection refused")}

	got, src, err := Resolve(context.Background(), cachedFile(), api, time.Second)
	if err != nil {
		t.Fatalf("unexpected error on network fallback: %v", err)
	}
	if src != SourceCached {
		t.Errorf("source = %v, want SourceCached", src)
	}
	if !hasEntry(got, "APP_ENV", "development") {
		t.Errorf("expected cached APP_ENV=development, got: %v", got)
	}
}
