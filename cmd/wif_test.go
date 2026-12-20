package cmd_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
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
		if req.JWKSURL != nil {
			out.JWKSURL = *req.JWKSURL
		}
		if req.StaticJWKS != nil {
			out.StaticJWKS = *req.StaticJWKS
		}
	}
	return out, nil
}

func (f *fakeWIFAPI) UpdateTrustPolicy(_ context.Context, _ api.TrustPolicyScope, _, policyID string, req api.TrustPolicyRequest) (api.TrustPolicy, error) {
	f.updateReq = req
	out := api.TrustPolicy{ID: policyID, Scope: "service", Provider: "kubernetes", Subject: req.Subject}
	if req.JWKSURL != nil {
		out.JWKSURL = *req.JWKSURL
	}
	if req.StaticJWKS != nil {
		out.StaticJWKS = *req.StaticJWKS
	}
	return out, nil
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

const samplePublicJWKS = `{"keys":[{"kty":"RSA","kid":"key-1","use":"sig","alg":"RS256","n":"abc","e":"AQAB"}]}`

func TestTrustPolicyCreate_JWKSURLAndStaticJWKS(t *testing.T) {
	t.Run("create with jwks-url", func(t *testing.T) {
		fake := &fakeWIFAPI{svc: api.Service{ID: "svc-k8s", Name: "api"}}
		var out bytes.Buffer
		env := &cmd.Env{ProjectID: "proj-1", Format: "table", Out: &out}

		err := cmd.RunTrustPolicyCreate(context.Background(), env, fake, cmd.TrustPolicyCreateOpts{
			Target:    cmd.TrustPolicyTarget{Service: "api"},
			Provider:  "kubernetes",
			IssuerURL: "https://kubernetes.default.svc.cluster.local",
			Audience:  "westyx-nexus",
			Subject:   "system:serviceaccount:default:api-sa",
			JWKSURL:   "https://jwks.internal.example.com/openid/v1/jwks",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if fake.createReq.JWKSURL == nil || *fake.createReq.JWKSURL != "https://jwks.internal.example.com/openid/v1/jwks" {
			t.Fatalf("unexpected JWKSURL: %+v", fake.createReq.JWKSURL)
		}
		if fake.createReq.StaticJWKS != nil {
			t.Fatalf("expected StaticJWKS nil, got: %+v", fake.createReq.StaticJWKS)
		}
		if !strings.Contains(out.String(), "JWKSMode:  jwks_url") {
			t.Errorf("expected JWKSMode jwks_url in output:\n%s", out.String())
		}
	})

	t.Run("create with static-jwks-file from disk", func(t *testing.T) {
		dir := t.TempDir()
		jwksPath := filepath.Join(dir, "jwks.json")
		if err := os.WriteFile(jwksPath, []byte("  \n"+samplePublicJWKS+"\n  "), 0o600); err != nil {
			t.Fatalf("write fixture: %v", err)
		}

		fake := &fakeWIFAPI{svc: api.Service{ID: "svc-k8s", Name: "api"}}
		var out bytes.Buffer
		env := &cmd.Env{ProjectID: "proj-1", Format: "table", Out: &out}

		err := cmd.RunTrustPolicyCreate(context.Background(), env, fake, cmd.TrustPolicyCreateOpts{
			Target:         cmd.TrustPolicyTarget{Service: "api"},
			Provider:       "kubernetes",
			IssuerURL:      "https://kubernetes.default.svc.cluster.local",
			Audience:       "westyx-nexus",
			Subject:        "system:serviceaccount:default:api-sa",
			StaticJWKSFile: jwksPath,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if fake.createReq.StaticJWKS == nil || string(*fake.createReq.StaticJWKS) != samplePublicJWKS {
			t.Fatalf("expected compacted StaticJWKS, got: %+v", fake.createReq.StaticJWKS)
		}
		if !strings.Contains(out.String(), "JWKSMode:  static_jwks") {
			t.Errorf("expected JWKSMode static_jwks in output:\n%s", out.String())
		}
	})

	t.Run("create with static-jwks-file from stdin", func(t *testing.T) {
		fake := &fakeWIFAPI{svc: api.Service{ID: "svc-k8s", Name: "api"}}
		var out bytes.Buffer
		env := &cmd.Env{ProjectID: "proj-1", Format: "table", Out: &out}

		err := cmd.RunTrustPolicyCreate(context.Background(), env, fake, cmd.TrustPolicyCreateOpts{
			Target:         cmd.TrustPolicyTarget{Service: "api"},
			Provider:       "kubernetes",
			IssuerURL:      "https://kubernetes.default.svc.cluster.local",
			Audience:       "westyx-nexus",
			Subject:        "system:serviceaccount:default:api-sa",
			StaticJWKSFile: "-",
			Stdin:          strings.NewReader(samplePublicJWKS),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if fake.createReq.StaticJWKS == nil || string(*fake.createReq.StaticJWKS) != samplePublicJWKS {
			t.Fatalf("expected compacted StaticJWKS from stdin, got: %+v", fake.createReq.StaticJWKS)
		}
	})
}

func TestTrustPolicyUpdate_JWKSModeSwitchAndClear(t *testing.T) {
	t.Run("update with jwks-url clears static_jwks to null", func(t *testing.T) {
		fake := &fakeWIFAPI{svc: api.Service{ID: "svc-k8s", Name: "api"}}
		var out bytes.Buffer
		env := &cmd.Env{ProjectID: "proj-1", Format: "table", Out: &out}

		err := cmd.RunTrustPolicyUpdate(context.Background(), env, fake, cmd.TrustPolicyUpdateOpts{
			Target:   cmd.TrustPolicyTarget{Service: "api"},
			PolicyID: "tp-1",
			JWKSURL:  "https://jwks.example.com/keys",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		raw, err := json.Marshal(fake.updateReq)
		if err != nil {
			t.Fatalf("marshal updateReq: %v", err)
		}
		if !strings.Contains(string(raw), `"jwks_url":"https://jwks.example.com/keys"`) ||
			!strings.Contains(string(raw), `"static_jwks":null`) {
			t.Fatalf("expected mode-switch payload, got: %s", string(raw))
		}
		if !strings.Contains(out.String(), "JWKSMode:  jwks_url") {
			t.Errorf("expected JWKSMode jwks_url in output:\n%s", out.String())
		}
	})

	t.Run("update with static-jwks-file clears jwks_url to empty string", func(t *testing.T) {
		fake := &fakeWIFAPI{svc: api.Service{ID: "svc-k8s", Name: "api"}}
		var out bytes.Buffer
		env := &cmd.Env{ProjectID: "proj-1", Format: "table", Out: &out}

		err := cmd.RunTrustPolicyUpdate(context.Background(), env, fake, cmd.TrustPolicyUpdateOpts{
			Target:         cmd.TrustPolicyTarget{Service: "api"},
			PolicyID:       "tp-1",
			StaticJWKSFile: "-",
			Stdin:          strings.NewReader(samplePublicJWKS),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		raw, err := json.Marshal(fake.updateReq)
		if err != nil {
			t.Fatalf("marshal updateReq: %v", err)
		}
		if !strings.Contains(string(raw), `"jwks_url":""`) ||
			!strings.Contains(string(raw), `"static_jwks":{`) {
			t.Fatalf("expected mode-switch payload, got: %s", string(raw))
		}
		if !strings.Contains(out.String(), "JWKSMode:  static_jwks") {
			t.Errorf("expected JWKSMode static_jwks in output:\n%s", out.String())
		}
	})

	t.Run("standalone clear-jwks succeeds and clears both fields", func(t *testing.T) {
		fake := &fakeWIFAPI{svc: api.Service{ID: "svc-k8s", Name: "api"}}
		var out bytes.Buffer
		env := &cmd.Env{ProjectID: "proj-1", Format: "table", Out: &out}

		err := cmd.RunTrustPolicyUpdate(context.Background(), env, fake, cmd.TrustPolicyUpdateOpts{
			Target:    cmd.TrustPolicyTarget{Service: "api"},
			PolicyID:  "tp-1",
			ClearJWKS: true,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		raw, err := json.Marshal(fake.updateReq)
		if err != nil {
			t.Fatalf("marshal updateReq: %v", err)
		}
		if !strings.Contains(string(raw), `"jwks_url":""`) ||
			!strings.Contains(string(raw), `"static_jwks":null`) {
			t.Fatalf("expected clear-jwks payload, got: %s", string(raw))
		}
		if !strings.Contains(out.String(), "JWKSMode:  oidc_discovery") {
			t.Errorf("expected JWKSMode oidc_discovery in output:\n%s", out.String())
		}
	})
}

func TestTrustPolicy_JWKSValidationRejections(t *testing.T) {
	fake := &fakeWIFAPI{svc: api.Service{ID: "svc-k8s", Name: "api"}}
	env := &cmd.Env{ProjectID: "proj-1", Format: "table", Out: &bytes.Buffer{}}

	oversizedModulus := strings.Repeat("a", 65*1024)
	oversizedJWKS := `{"keys":[{"kty":"RSA","kid":"big","n":"` + oversizedModulus + `","e":"AQAB"}]}`

	createCases := []struct {
		name string
		opts cmd.TrustPolicyCreateOpts
	}{
		{
			name: "mutually exclusive jwks-url and static-jwks-file",
			opts: cmd.TrustPolicyCreateOpts{
				Target:         cmd.TrustPolicyTarget{Service: "api"},
				Provider:       "kubernetes",
				IssuerURL:      "https://issuer",
				Audience:       "westyx-nexus",
				Subject:        "sub",
				JWKSURL:        "https://jwks.example.com",
				StaticJWKSFile: "-",
				Stdin:          strings.NewReader(samplePublicJWKS),
			},
		},
		{
			name: "non-kubernetes provider rejected on create",
			opts: cmd.TrustPolicyCreateOpts{
				Target:    cmd.TrustPolicyTarget{Service: "api"},
				Provider:  "oidc",
				IssuerURL: "https://issuer",
				Audience:  "westyx-nexus",
				Subject:   "sub",
				JWKSURL:   "https://jwks.example.com",
			},
		},
		{
			name: "non-https jwks-url rejected",
			opts: cmd.TrustPolicyCreateOpts{
				Target:    cmd.TrustPolicyTarget{Service: "api"},
				Provider:  "kubernetes",
				IssuerURL: "https://issuer",
				Audience:  "westyx-nexus",
				Subject:   "sub",
				JWKSURL:   "http://jwks.example.com",
			},
		},
		{
			name: "private key field in second keys entry rejected",
			opts: cmd.TrustPolicyCreateOpts{
				Target:         cmd.TrustPolicyTarget{Service: "api"},
				Provider:       "kubernetes",
				IssuerURL:      "https://issuer",
				Audience:       "westyx-nexus",
				Subject:        "sub",
				StaticJWKSFile: "-",
				Stdin:          strings.NewReader(`{"keys":[{"kty":"RSA","kid":"k1","n":"a","e":"AQAB"},{"kty":"RSA","kid":"k2","n":"b","e":"AQAB","d":"secret"}]}`),
			},
		},
		{
			name: "non-RSA kty rejected",
			opts: cmd.TrustPolicyCreateOpts{
				Target:         cmd.TrustPolicyTarget{Service: "api"},
				Provider:       "kubernetes",
				IssuerURL:      "https://issuer",
				Audience:       "westyx-nexus",
				Subject:        "sub",
				StaticJWKSFile: "-",
				Stdin:          strings.NewReader(`{"keys":[{"kty":"EC","kid":"k1"}]}`),
			},
		},
		{
			name: "missing kid rejected",
			opts: cmd.TrustPolicyCreateOpts{
				Target:         cmd.TrustPolicyTarget{Service: "api"},
				Provider:       "kubernetes",
				IssuerURL:      "https://issuer",
				Audience:       "westyx-nexus",
				Subject:        "sub",
				StaticJWKSFile: "-",
				Stdin:          strings.NewReader(`{"keys":[{"kty":"RSA","kid":"   "}]}`),
			},
		},
		{
			name: "compacted static jwks over 64 KiB rejected",
			opts: cmd.TrustPolicyCreateOpts{
				Target:         cmd.TrustPolicyTarget{Service: "api"},
				Provider:       "kubernetes",
				IssuerURL:      "https://issuer",
				Audience:       "westyx-nexus",
				Subject:        "sub",
				StaticJWKSFile: "-",
				Stdin:          strings.NewReader(oversizedJWKS),
			},
		},
	}

	for _, tc := range createCases {
		t.Run(tc.name, func(t *testing.T) {
			err := cmd.RunTrustPolicyCreate(context.Background(), env, fake, tc.opts)
			var cliErr *clierror.CLIError
			if !errors.As(err, &cliErr) || cliErr.Code != 2 {
				t.Errorf("expected ErrUsage (code 2), got: %v", err)
			}
		})
	}

	t.Run("update clear-jwks combined with jwks-url rejected", func(t *testing.T) {
		err := cmd.RunTrustPolicyUpdate(context.Background(), env, fake, cmd.TrustPolicyUpdateOpts{
			Target:    cmd.TrustPolicyTarget{Service: "api"},
			PolicyID:  "tp-1",
			ClearJWKS: true,
			JWKSURL:   "https://jwks.example.com",
		})
		var cliErr *clierror.CLIError
		if !errors.As(err, &cliErr) || cliErr.Code != 2 {
			t.Errorf("expected ErrUsage (code 2), got: %v", err)
		}
	})

	t.Run("update non-kubernetes provider with jwks-url rejected", func(t *testing.T) {
		err := cmd.RunTrustPolicyUpdate(context.Background(), env, fake, cmd.TrustPolicyUpdateOpts{
			Target:   cmd.TrustPolicyTarget{Service: "api"},
			PolicyID: "tp-1",
			Provider: "gcp",
			JWKSURL:  "https://jwks.example.com",
		})
		var cliErr *clierror.CLIError
		if !errors.As(err, &cliErr) || cliErr.Code != 2 {
			t.Errorf("expected ErrUsage (code 2), got: %v", err)
		}
	})
}

func TestTrustPolicyGet_DisplaysJWKSMode(t *testing.T) {
	fake := &fakeWIFAPI{
		svc: api.Service{ID: "svc-k8s", Name: "api"},
		policy: api.TrustPolicy{
			ID:         "tp-1",
			Scope:      "service",
			Provider:   "kubernetes",
			Subject:    "system:serviceaccount:default:api-sa",
			IssuerURL:  "https://kubernetes.default.svc.cluster.local",
			Audience:   "westyx-nexus",
			StaticJWKS: json.RawMessage(samplePublicJWKS),
		},
	}
	var out bytes.Buffer
	env := &cmd.Env{ProjectID: "proj-1", Format: "table", Out: &out}

	if err := cmd.RunTrustPolicyGet(context.Background(), env, fake, cmd.TrustPolicyTarget{Service: "api"}, "tp-1"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out.String(), "JWKS MODE") || !strings.Contains(out.String(), "static_jwks") {
		t.Errorf("expected JWKS MODE static_jwks in table output:\n%s", out.String())
	}
}
