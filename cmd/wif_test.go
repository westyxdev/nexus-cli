package cmd_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/westyxdev/nexus-cli/cmd"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
)

type fakeWIFAPI struct {
	svc             api.Service
	svcErr          error
	policies        []api.TrustPolicy
	policy          api.TrustPolicy
	listScope       api.TrustPolicyScope
	listParent      string
	createScope     api.TrustPolicyScope
	createParent    string
	createReq       api.TrustPolicyRequest
	updateReq       api.TrustPolicyRequest
	deletedID       string
	migrationStatus api.AuthMigrationStatus
	startedTarget   string
	extendedDays    int
	completed       bool
	cancelled       bool
	lastFinalizeReq api.AuthMigrationFinalizeRequest
	finalizeErr     error
}

func (f *fakeWIFAPI) GetService(_ context.Context, _, _, _ string) (api.Service, error) {
	return f.svc, f.svcErr
}

func (f *fakeWIFAPI) ListTrustPolicies(_ context.Context, scope api.TrustPolicyScope, parentID string) ([]api.TrustPolicy, error) {
	f.listScope = scope
	f.listParent = parentID
	return f.policies, nil
}

func (f *fakeWIFAPI) GetTrustPolicy(_ context.Context, _ api.TrustPolicyScope, _, _ string) (api.TrustPolicy, error) {
	return f.policy, nil
}

func (f *fakeWIFAPI) CreateTrustPolicy(_ context.Context, scope api.TrustPolicyScope, parentID string, req api.TrustPolicyRequest) (api.TrustPolicy, error) {
	f.createScope = scope
	f.createParent = parentID
	f.createReq = req
	out := f.policy
	if out.ID == "" {
		out = api.TrustPolicy{
			ID:          "tp-created",
			Scope:       string(scope),
			ParentID:    parentID,
			Provider:    req.Provider,
			IssuerURL:   req.IssuerURL,
			Audience:    req.Audience,
			Subject:     req.Subject,
			Description: "",
		}
		if req.Description != nil {
			out.Description = *req.Description
		}
	}
	return out, nil
}

func (f *fakeWIFAPI) UpdateTrustPolicy(_ context.Context, _ api.TrustPolicyScope, _, policyID string, req api.TrustPolicyRequest) (api.TrustPolicy, error) {
	f.updateReq = req
	return api.TrustPolicy{ID: policyID, Scope: "service", Provider: "gcp", Subject: req.Subject}, nil
}

func (f *fakeWIFAPI) DeleteTrustPolicy(_ context.Context, _ api.TrustPolicyScope, _, policyID string) error {
	f.deletedID = policyID
	return nil
}

func (f *fakeWIFAPI) GetAuthMigration(_ context.Context, _ string) (api.AuthMigrationStatus, error) {
	return f.migrationStatus, nil
}

func (f *fakeWIFAPI) StartAuthMigration(_ context.Context, _, target string) error {
	f.startedTarget = target
	return nil
}

func (f *fakeWIFAPI) CompleteAuthMigration(_ context.Context, _ string, opts api.AuthMigrationFinalizeRequest) error {
	f.completed = true
	f.lastFinalizeReq = opts
	return f.finalizeErr
}

func (f *fakeWIFAPI) CancelAuthMigration(_ context.Context, _ string, opts api.AuthMigrationFinalizeRequest) error {
	f.cancelled = true
	f.lastFinalizeReq = opts
	return f.finalizeErr
}

func (f *fakeWIFAPI) ExtendAuthMigration(_ context.Context, _ string, additionalDays int) error {
	f.extendedDays = additionalDays
	return nil
}

func TestTrustPolicyList_ServiceAndProjectScopes(t *testing.T) {
	fake := &fakeWIFAPI{
		svc: api.Service{ID: "svc-1", Name: "payments"},
		policies: []api.TrustPolicy{
			{ID: "tp-1", Scope: "service", Provider: "gcp", Subject: "102938", IssuerURL: "https://accounts.google.com", Audience: "https://api.westyx.cloud"},
		},
	}

	var out bytes.Buffer
	env := &cmd.Env{ProjectID: "proj-1", Format: "table", Out: &out}
	err := cmd.RunTrustPolicyList(context.Background(), env, fake, cmd.TrustPolicyTarget{Service: "payments"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if fake.listScope != api.TrustPolicyScopeService || fake.listParent != "svc-1" {
		t.Errorf("got scope=%q parent=%q", fake.listScope, fake.listParent)
	}
	if !strings.Contains(out.String(), "tp-1") || !strings.Contains(out.String(), "gcp") {
		t.Errorf("unexpected table output:\n%s", out.String())
	}

	out.Reset()
	err = cmd.RunTrustPolicyList(context.Background(), env, fake, cmd.TrustPolicyTarget{ProjectScope: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if fake.listScope != api.TrustPolicyScopeProject || fake.listParent != "proj-1" {
		t.Errorf("got scope=%q parent=%q", fake.listScope, fake.listParent)
	}
}

func TestTrustPolicyCreate_ProjectScopeEmitsIsolationHintToStderr(t *testing.T) {
	fake := &fakeWIFAPI{}
	var out, errOut bytes.Buffer
	env := &cmd.Env{ProjectID: "proj-1", Format: "json", Out: &out, Err: &errOut}

	err := cmd.RunTrustPolicyCreate(context.Background(), env, fake, cmd.TrustPolicyCreateOpts{
		Target:      cmd.TrustPolicyTarget{ProjectScope: true},
		Provider:    "gcp",
		IssuerURL:   "https://accounts.google.com",
		Audience:    "https://api.westyx.cloud",
		Subject:     "10987654321",
		Claims:      []string{"email=sa@proj.iam.gserviceaccount.com"},
		Description: "shared gcp policy",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if fake.createScope != api.TrustPolicyScopeProject || fake.createParent != "proj-1" {
		t.Errorf("unexpected scope/parent: %q / %q", fake.createScope, fake.createParent)
	}
	if fake.createReq.ClaimsConstraint == nil || (*fake.createReq.ClaimsConstraint)["email"] != "sa@proj.iam.gserviceaccount.com" {
		t.Errorf("claims not parsed: %+v", fake.createReq.ClaimsConstraint)
	}
	if !strings.Contains(errOut.String(), "per-service isolation") {
		t.Errorf("expected isolation hint on stderr, got: %q", errOut.String())
	}
	var decoded api.TrustPolicy
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatalf("stdout must remain valid JSON when hint is printed: %v\nstdout=%s", err, out.String())
	}
	if decoded.ID != "tp-created" {
		t.Errorf("unexpected decoded policy: %+v", decoded)
	}
}

func TestTrustPolicyCreate_AWSIAMDoesNotRequireIssuerOrAudience(t *testing.T) {
	fake := &fakeWIFAPI{svc: api.Service{ID: "svc-aws", Name: "orders"}}
	var out, errOut bytes.Buffer
	env := &cmd.Env{ProjectID: "proj-1", Format: "table", Out: &out, Err: &errOut}

	err := cmd.RunTrustPolicyCreate(context.Background(), env, fake, cmd.TrustPolicyCreateOpts{
		Target:   cmd.TrustPolicyTarget{Service: "orders"},
		Provider: "aws_iam",
		Subject:  "arn:aws:iam::123456789012:role/orders-app",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if errOut.Len() != 0 {
		t.Errorf("service scope should not emit project isolation hint, got: %q", errOut.String())
	}
	if !strings.Contains(out.String(), "Trust policy created") {
		t.Errorf("unexpected output: %s", out.String())
	}
}

func TestTrustPolicyCreate_ValidationErrors(t *testing.T) {
	fake := &fakeWIFAPI{svc: api.Service{ID: "svc-1", Name: "app"}}
	env := &cmd.Env{ProjectID: "proj-1", Format: "table", Out: &bytes.Buffer{}}

	cases := []struct {
		name string
		opts cmd.TrustPolicyCreateOpts
	}{
		{
			name: "missing scope",
			opts: cmd.TrustPolicyCreateOpts{Provider: "aws_iam", Subject: "arn:aws:iam::1:role/a"},
		},
		{
			name: "mutually exclusive scope",
			opts: cmd.TrustPolicyCreateOpts{
				Target:   cmd.TrustPolicyTarget{Service: "app", ProjectScope: true},
				Provider: "aws_iam",
				Subject:  "arn:aws:iam::1:role/a",
			},
		},
		{
			name: "invalid provider",
			opts: cmd.TrustPolicyCreateOpts{
				Target:   cmd.TrustPolicyTarget{Service: "app"},
				Provider: "unknown",
				Subject:  "sub",
			},
		},
		{
			name: "invalid claims syntax",
			opts: cmd.TrustPolicyCreateOpts{
				Target:    cmd.TrustPolicyTarget{Service: "app"},
				Provider:  "gcp",
				IssuerURL: "https://accounts.google.com",
				Audience:  "aud",
				Subject:   "sub",
				Claims:    []string{"missing-equals"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := cmd.RunTrustPolicyCreate(context.Background(), env, fake, tc.opts)
			var cliErr *clierror.CLIError
			if !errors.As(err, &cliErr) || cliErr.Code != 2 {
				t.Errorf("expected ErrUsage (code 2), got: %v", err)
			}
		})
	}
}

func TestTrustPolicyDelete_RequiresYesWithoutTTY(t *testing.T) {
	fake := &fakeWIFAPI{svc: api.Service{ID: "svc-1", Name: "app"}}
	var out bytes.Buffer
	env := &cmd.Env{ProjectID: "proj-1", Format: "table", Out: &out}

	err := cmd.RunTrustPolicyDelete(context.Background(), env, fake, cmd.TrustPolicyTarget{Service: "app"}, "tp-1", false)
	if err == nil {
		t.Fatal("expected refusal without --yes in non-TTY mode")
	}
	if fake.deletedID != "" {
		t.Errorf("policy must not be deleted without confirmation")
	}

	if err := cmd.RunTrustPolicyDelete(context.Background(), env, fake, cmd.TrustPolicyTarget{Service: "app"}, "tp-1", true); err != nil {
		t.Fatalf("unexpected error with --yes: %v", err)
	}
	if fake.deletedID != "tp-1" {
		t.Errorf("expected tp-1 deleted, got %q", fake.deletedID)
	}
}

func TestServiceAuthMigration_Lifecycle(t *testing.T) {
	fake := &fakeWIFAPI{
		svc: api.Service{ID: "svc-1", Name: "payments"},
		migrationStatus: api.AuthMigrationStatus{
			AuthMode:      "both",
			Source:        "api_key",
			Target:        "wif",
			StartedAt:     "2026-12-01T00:00:00Z",
			DeadlineAt:    "2026-12-15T00:00:00Z",
			DaysRemaining: 14,
		},
	}
	var out bytes.Buffer
	env := &cmd.Env{ProjectID: "proj-1", Format: "table", Out: &out}

	if err := cmd.RunServiceAuthMigrationGet(context.Background(), env, fake, "payments", "prod"); err != nil {
		t.Fatalf("get error: %v", err)
	}
	if !strings.Contains(out.String(), "api_key -> wif") {
		t.Errorf("unexpected get output:\n%s", out.String())
	}

	out.Reset()
	if err := cmd.RunServiceAuthMigrationStart(context.Background(), env, fake, "payments", "prod", "wif"); err != nil {
		t.Fatalf("start error: %v", err)
	}
	if fake.startedTarget != "wif" {
		t.Errorf("expected target wif, got %q", fake.startedTarget)
	}

	out.Reset()
	if err := cmd.RunServiceAuthMigrationExtend(context.Background(), env, fake, "payments", "prod", 7); err != nil {
		t.Fatalf("extend error: %v", err)
	}
	if fake.extendedDays != 7 {
		t.Errorf("expected 7 days, got %d", fake.extendedDays)
	}

	out.Reset()
	if err := cmd.RunServiceAuthMigrationComplete(context.Background(), env, fake, "payments", "prod", cmd.AuthMigrationFinalizeOpts{
		Yes:                         true,
		CleanupServiceTrustPolicies: true,
		AcknowledgeMissingAPIKey:    true,
	}); err != nil {
		t.Fatalf("complete error: %v", err)
	}
	if !fake.completed || !fake.lastFinalizeReq.CleanupServiceTrustPolicies || !fake.lastFinalizeReq.AcknowledgeMissingAPIKey {
		t.Errorf("expected complete with flags, got completed=%v req=%+v", fake.completed, fake.lastFinalizeReq)
	}

	out.Reset()
	if err := cmd.RunServiceAuthMigrationCancel(context.Background(), env, fake, "payments", "prod", cmd.AuthMigrationFinalizeOpts{
		Yes:                         true,
		CleanupServiceTrustPolicies: true,
	}); err != nil {
		t.Fatalf("cancel error: %v", err)
	}
	if !fake.cancelled || !fake.lastFinalizeReq.CleanupServiceTrustPolicies || fake.lastFinalizeReq.AcknowledgeMissingAPIKey {
		t.Errorf("expected cancel with cleanup flag, got cancelled=%v req=%+v", fake.cancelled, fake.lastFinalizeReq)
	}
}

func TestServiceAuthMigration_MissingAPIKeyGuidance(t *testing.T) {
	fake := &fakeWIFAPI{
		svc:         api.Service{ID: "svc-1", Name: "payments"},
		finalizeErr: api.ErrMissingActiveAPIKey,
	}
	var out bytes.Buffer
	env := &cmd.Env{ProjectID: "proj-1", Format: "table", Out: &out}

	err := cmd.RunServiceAuthMigrationComplete(context.Background(), env, fake, "payments", "prod", cmd.AuthMigrationFinalizeOpts{Yes: true})
	if err == nil || !strings.Contains(err.Error(), "--acknowledge-missing-api-key") {
		t.Fatalf("expected actionable missing-key guidance on complete, got %v", err)
	}
	err = cmd.RunServiceAuthMigrationCancel(context.Background(), env, fake, "payments", "prod", cmd.AuthMigrationFinalizeOpts{})
	if err == nil || !strings.Contains(err.Error(), "--acknowledge-missing-api-key") {
		t.Fatalf("expected actionable missing-key guidance on cancel, got %v", err)
	}
}

func TestTrustPolicyUpdate_ClearClaimsAndEmptyRejection(t *testing.T) {
	fake := &fakeWIFAPI{svc: api.Service{ID: "svc-1", Name: "app"}}
	var out bytes.Buffer
	env := &cmd.Env{ProjectID: "proj-1", Format: "table", Out: &out}

	// Empty update must fail with ErrUsage.
	err := cmd.RunTrustPolicyUpdate(context.Background(), env, fake, cmd.TrustPolicyUpdateOpts{
		Target:   cmd.TrustPolicyTarget{Service: "app"},
		PolicyID: "tp-1",
	})
	var cliErr *clierror.CLIError
	if !errors.As(err, &cliErr) || cliErr.Code != 2 {
		t.Fatalf("expected ErrUsage (code 2) for empty update, got: %v", err)
	}

	// --clear-claims must send a non-nil pointer to an empty map (serializes as {}).
	err = cmd.RunTrustPolicyUpdate(context.Background(), env, fake, cmd.TrustPolicyUpdateOpts{
		Target:         cmd.TrustPolicyTarget{Service: "app"},
		PolicyID:       "tp-1",
		ClearClaims:    true,
		HasDescription: true,
		Description:    "",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if fake.updateReq.ClaimsConstraint == nil || len(*fake.updateReq.ClaimsConstraint) != 0 {
		t.Errorf("expected pointer to empty map, got: %+v", fake.updateReq.ClaimsConstraint)
	}
	raw, _ := json.Marshal(fake.updateReq)
	if !strings.Contains(string(raw), `"claims_constraint":{}`) {
		t.Errorf("expected serialized empty claims_constraint, got: %s", string(raw))
	}
	if fake.updateReq.Description == nil || *fake.updateReq.Description != "" {
		t.Errorf("expected empty description pointer, got: %+v", fake.updateReq.Description)
	}
}
