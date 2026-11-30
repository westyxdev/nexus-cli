package cmd

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/westyxdev/nexus-cli/internal/api"
)

type fakeContextLookup struct {
	tenants        []api.Tenant
	projects       map[string][]api.Project
	err            error
	tenantCalls    int
	projectCalls   int
	scopedTenantID string
	scopedBeforeP  string
}

func (f *fakeContextLookup) SetTenantID(id string) {
	f.scopedTenantID = id
}

func (f *fakeContextLookup) GetTenants(context.Context) ([]api.Tenant, error) {
	f.tenantCalls++
	return f.tenants, f.err
}

func (f *fakeContextLookup) GetProjects(_ context.Context, tenantID string) ([]api.Project, error) {
	f.projectCalls++
	f.scopedBeforeP = f.scopedTenantID
	return f.projects[tenantID], f.err
}

const (
	tenantID  = "7565e284-e100-4b05-970a-acf6b7dd4504"
	projectID = "14ecd107-375c-4bc5-b5f7-f926b6c1e807"
)

func lookupFixture() *fakeContextLookup {
	return &fakeContextLookup{
		tenants:  []api.Tenant{{ID: tenantID, Name: "Westyx Kft."}},
		projects: map[string][]api.Project{tenantID: {{ID: projectID, Name: "example.com"}}},
	}
}

// A hand-written workspace names things; every API call needs the ids.
func TestResolveContextNames_NamesBecomeIDs(t *testing.T) {
	var errOut bytes.Buffer
	f := lookupFixture()
	gotT, gotP := resolveContextNames(context.Background(), f, &errOut, "Westyx Kft.", "example.com")
	if gotT != tenantID || gotP != projectID {
		t.Errorf("got %q / %q", gotT, gotP)
	}
	if f.scopedBeforeP != tenantID {
		t.Errorf("SetTenantID must run before GetProjects; scopedBeforeP = %q", f.scopedBeforeP)
	}
	if errOut.Len() != 0 {
		t.Errorf("no notice on success; got %q", errOut.String())
	}
}

// What dev setup writes costs nothing: ids are used as they are.
func TestResolveContextNames_IDsNeedNoCall(t *testing.T) {
	f := lookupFixture()
	gotT, gotP := resolveContextNames(context.Background(), f, &bytes.Buffer{}, tenantID, projectID)
	if gotT != tenantID || gotP != projectID || f.tenantCalls+f.projectCalls != 0 {
		t.Errorf("ids must pass through without a call; got %q / %q, calls %d", gotT, gotP, f.tenantCalls+f.projectCalls)
	}
}

func TestResolveContextNames_FailureKeepsTheValueAndSaysWhy(t *testing.T) {
	var errOut bytes.Buffer
	f := &fakeContextLookup{err: errors.New("dial tcp: connection refused")}
	gotT, gotP := resolveContextNames(context.Background(), f, &errOut, "Westyx Kft.", "example.com")
	if gotT != "Westyx Kft." || gotP != "example.com" {
		t.Errorf("an unresolvable name is kept; got %q / %q", gotT, gotP)
	}
	if !bytes.Contains(errOut.Bytes(), []byte(`could not resolve tenant "Westyx Kft."`)) {
		t.Errorf("the notice must say what failed; got %q", errOut.String())
	}
	if f.projectCalls != 0 {
		t.Error("a project cannot be looked up under a tenant that did not resolve")
	}
}
