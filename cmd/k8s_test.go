package cmd_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/cmd"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
)

type fakeK8sServiceAPI struct {
	svc api.Service
	err error
}

func (f *fakeK8sServiceAPI) GetService(_ context.Context, _, _, _ string) (api.Service, error) {
	return f.svc, f.err
}

const goldenOperatorWIF = `apiVersion: nexus.westyx.dev/v1alpha1
kind: NexusSecret
metadata:
  name: payments
  namespace: prod
spec:
  endpoint: https://payments.nexus.westyx.cloud
  auth:
    wif:
      serviceAccountRef:
        name: payments-sa
  refreshInterval: 5m
  targetSecret:
    name: payments-secrets
    type: Opaque
    decodeBase64Files: true
  targetConfigMap:
    name: payments-config
  rollout:
    enabled: true
    workloads:
      - kind: Deployment
        name: payments-api
`

const goldenOperatorAPIKey = `# Replace the placeholder below with a Nexus backend API key (wxs_ prefix; env-scope read-only recommended). Never commit real keys to Git.
apiVersion: v1
kind: Secret
metadata:
  name: payments-nexus-api-key
  namespace: default
  labels:
    nexus.westyx.dev/type: api-key
type: Opaque
stringData:
  api-key: "<replace-with-wxs-read-only-key>"
---
apiVersion: nexus.westyx.dev/v1alpha1
kind: NexusSecret
metadata:
  name: payments
  namespace: default
spec:
  endpoint: https://payments.nexus.westyx.cloud
  auth:
    apiKeySecretRef:
      name: payments-nexus-api-key
      key: api-key
  refreshInterval: 5m
  targetSecret:
    name: payments-secrets
    type: Opaque
    decodeBase64Files: true
`

const goldenESOWebhook = `# Replace the placeholder below with a Nexus backend API key (wxs_ prefix; env-scope read-only recommended). Never commit real keys to Git.
apiVersion: v1
kind: Secret
metadata:
  name: payments-nexus-webhook-key
  namespace: default
  labels:
    external-secrets.io/type: webhook
type: Opaque
stringData:
  apiKey: "<replace-with-wxs-read-only-key>"
---
apiVersion: external-secrets.io/v1
kind: SecretStore
metadata:
  name: payments-webhook-store
  namespace: default
spec:
  provider:
    webhook:
      url: "https://payments.nexus.westyx.cloud/v1/sync?format=secrets_kv"
      method: GET
      result:
        jsonPath: "$"
      headers:
        X-Nexus-API-Key: "{{ .auth.apiKey }}"
      secrets:
        - name: auth
          secretRef:
            name: payments-nexus-webhook-key
            key: apiKey
---
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: payments-webhook
  namespace: default
spec:
  refreshInterval: 1m
  secretStoreRef:
    name: payments-webhook-store
    kind: SecretStore
  target:
    name: payments-secrets
    creationPolicy: Owner
  dataFrom:
    - extract:
        key: all
`

const goldenESOBridgeWIF = `apiVersion: nexus.westyx.dev/v1alpha1
kind: NexusConnection
metadata:
  name: payments-conn
  namespace: apps
spec:
  endpoint: https://payments.nexus.westyx.cloud
  auth:
    wif:
      serviceAccountRef:
        name: payments-sa
  esoBridge:
    allowedCallers:
      - serviceAccountName: payments-eso-sa
        tokenSecretName: payments-eso-bridge-token
---
apiVersion: external-secrets.io/v1
kind: SecretStore
metadata:
  name: payments-bridge-store
  namespace: apps
spec:
  provider:
    webhook:
      url: "https://nexus-k8s-operator.nexus-system.svc:9443/v1/connections/payments-conn/secrets"
      method: GET
      result:
        jsonPath: "$"
      caProvider:
        type: ConfigMap
        name: nexus-eso-bridge-ca
        key: ca.crt
      headers:
        Authorization: "Bearer {{ .auth.token }}"
      secrets:
        - name: auth
          secretRef:
            name: payments-eso-bridge-token
            key: token
---
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: payments-bridge
  namespace: apps
spec:
  refreshInterval: 1m
  secretStoreRef:
    name: payments-bridge-store
    kind: SecretStore
  target:
    name: payments-secrets
    creationPolicy: Owner
  dataFrom:
    - extract:
        key: all
`

func TestRunK8sInit_GoldenManifests(t *testing.T) {
	backendSvc := api.Service{
		ID:       "svc-1",
		Name:     "payments",
		Slug:     "payments",
		Kind:     "backend",
		Endpoint: "https://payments.nexus.westyx.cloud/",
	}

	tests := []struct {
		name         string
		opts         cmd.K8sInitOpts
		wantYAML     string
		wantErrHints []string
		wantNoHint   bool
		forbiddenSub string
	}{
		{
			name: "operator wif with configmap and rollout",
			opts: cmd.K8sInitOpts{
				Service:           "payments",
				Mode:              "operator",
				Auth:              "wif",
				Namespace:         "prod",
				TargetConfigMap:   "payments-config",
				RolloutDeployment: "payments-api",
			},
			wantYAML: goldenOperatorWIF,
			wantErrHints: []string{
				"kubectl -n prod create serviceaccount payments-sa",
				"westyx wif trust-policy create --service payments --provider kubernetes --permission-scope read",
				"system:serviceaccount:prod:payments-sa",
				"westyx service auth-migration start payments --target wif",
			},
			forbiddenSub: "includeConfigs",
		},
		{
			name: "operator api-key with service-url",
			opts: cmd.K8sInitOpts{
				ServiceURL: "https://payments.nexus.westyx.cloud/",
				Mode:       "operator",
				Auth:       "api-key",
			},
			wantYAML:   goldenOperatorAPIKey,
			wantNoHint: true,
		},
		{
			name: "eso-webhook auto-forces api-key and trims trailing slash",
			opts: cmd.K8sInitOpts{
				Service: "payments",
				Mode:    "eso-webhook",
			},
			wantYAML:   goldenESOWebhook,
			wantNoHint: true,
		},
		{
			name: "eso-bridge wif uses namespaced SecretStore and caProvider",
			opts: cmd.K8sInitOpts{
				Service:   "payments",
				Mode:      "eso-bridge",
				Namespace: "apps",
			},
			wantYAML: goldenESOBridgeWIF,
			wantErrHints: []string{
				"kubectl -n apps create serviceaccount payments-sa",
				"kubectl -n apps create serviceaccount payments-eso-sa",
				"--set mode=all --set esoBridge.enabled=true --set esoBridge.tlsSecretName=nexus-eso-bridge-tls",
				"mode=eso-bridge",
				"nexus-eso-bridge-ca",
				"ca.crt",
				"westyx wif trust-policy create --service payments --provider kubernetes --permission-scope read",
				"system:serviceaccount:apps:payments-sa",
				"westyx service auth-migration start payments --target wif",
				"--target-secret",
			},
			forbiddenSub: "ClusterSecretStore",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out, errOut bytes.Buffer
			env := &cmd.Env{ProjectID: "proj-1", Out: &out, Err: &errOut}
			fake := &fakeK8sServiceAPI{svc: backendSvc}

			err := cmd.RunK8sInit(context.Background(), env, fake, tt.opts)
			require.NoError(t, err)
			assert.Equal(t, tt.wantYAML, out.String())
			for _, wantHint := range tt.wantErrHints {
				assert.Contains(t, errOut.String(), wantHint)
			}
			if strings.Contains(errOut.String(), "westyx wif trust-policy create") &&
				strings.Contains(errOut.String(), "westyx service auth-migration start") {
				assert.Less(
					t,
					strings.Index(errOut.String(), "westyx wif trust-policy create"),
					strings.Index(errOut.String(), "westyx service auth-migration start"),
					"trust policy hint must appear before auth-migration hint",
				)
			}
			if tt.wantNoHint {
				assert.Empty(t, errOut.String())
			}
			if tt.forbiddenSub != "" {
				assert.NotContains(t, out.String(), tt.forbiddenSub)
			}
		})
	}
}

func TestRunK8sInit_RefreshIntervalAndHints(t *testing.T) {
	t.Parallel()

	t.Run("operator custom refresh-interval at 30s minimum", func(t *testing.T) {
		t.Parallel()
		var out, errOut bytes.Buffer
		env := &cmd.Env{Out: &out, Err: &errOut}
		err := cmd.RunK8sInit(context.Background(), env, nil, cmd.K8sInitOpts{
			ServiceURL:      "https://payments.nexus.westyx.cloud",
			Mode:            "operator",
			Auth:            "api-key",
			RefreshInterval: "30s",
		})
		require.NoError(t, err)
		assert.Contains(t, out.String(), "  refreshInterval: 30s\n")
	})

	t.Run("eso-webhook custom refresh-interval below 30s allowed", func(t *testing.T) {
		t.Parallel()
		var out, errOut bytes.Buffer
		env := &cmd.Env{Out: &out, Err: &errOut}
		err := cmd.RunK8sInit(context.Background(), env, nil, cmd.K8sInitOpts{
			ServiceURL:      "https://payments.nexus.westyx.cloud",
			Mode:            "eso-webhook",
			RefreshInterval: "15s",
		})
		require.NoError(t, err)
		assert.Contains(t, out.String(), "  refreshInterval: 15s\n")
	})

	t.Run("eso-bridge custom refresh-interval and api-key hint excludes WIF steps", func(t *testing.T) {
		t.Parallel()
		var out, errOut bytes.Buffer
		env := &cmd.Env{Out: &out, Err: &errOut}
		err := cmd.RunK8sInit(context.Background(), env, nil, cmd.K8sInitOpts{
			ServiceURL:      "https://payments.nexus.westyx.cloud",
			Mode:            "eso-bridge",
			Auth:            "api-key",
			Namespace:       "apps",
			RefreshInterval: "2m",
		})
		require.NoError(t, err)
		assert.Contains(t, out.String(), "  refreshInterval: 2m\n")
		assert.Contains(t, errOut.String(), "kubectl -n apps create serviceaccount payments-eso-sa")
		assert.Contains(t, errOut.String(), "--set mode=all --set esoBridge.enabled=true --set esoBridge.tlsSecretName=nexus-eso-bridge-tls")
		assert.Contains(t, errOut.String(), "mode=eso-bridge")
		assert.Contains(t, errOut.String(), "nexus-eso-bridge-ca")
		assert.Contains(t, errOut.String(), "ca.crt")
		assert.Contains(t, errOut.String(), "--target-secret")
		assert.NotContains(t, errOut.String(), "westyx wif trust-policy create")
		assert.NotContains(t, errOut.String(), "auth-migration")
	})

	t.Run("quiet mode suppresses hints", func(t *testing.T) {
		t.Parallel()
		var out, errOut bytes.Buffer
		env := &cmd.Env{Quiet: true, Out: &out, Err: &errOut}
		err := cmd.RunK8sInit(context.Background(), env, nil, cmd.K8sInitOpts{
			ServiceURL: "https://payments.nexus.westyx.cloud",
			Mode:       "eso-bridge",
		})
		require.NoError(t, err)
		assert.Empty(t, errOut.String())
	})
}

func TestRunK8sInit_WIFHintsEnvAndScope(t *testing.T) {
	t.Parallel()

	backendSvc := api.Service{
		ID:       "svc-1",
		Name:     "payments",
		Slug:     "payments",
		Kind:     "backend",
		Endpoint: "https://payments.nexus.westyx.cloud",
	}

	tests := []struct {
		name               string
		opts               cmd.K8sInitOpts
		wantTrustPolicyCmd string
		wantMigrationCmd   string
		wantNoEnvFlag      bool
	}{
		{
			name: "operator wif without env omits --env and sets read scope",
			opts: cmd.K8sInitOpts{
				Service:   "payments",
				Mode:      "operator",
				Auth:      "wif",
				Namespace: "prod",
			},
			wantTrustPolicyCmd: "westyx wif trust-policy create --service payments --provider kubernetes --permission-scope read --issuer <k8s-oidc-issuer-url> --audience westyx-nexus --subject system:serviceaccount:prod:payments-sa",
			wantMigrationCmd:   "westyx service auth-migration start payments --target wif",
			wantNoEnvFlag:      true,
		},
		{
			name: "operator wif with env includes --env in both hints",
			opts: cmd.K8sInitOpts{
				Service:   "payments",
				Env:       "staging",
				Mode:      "operator",
				Auth:      "wif",
				Namespace: "staging",
			},
			wantTrustPolicyCmd: "westyx wif trust-policy create --service payments --env staging --provider kubernetes --permission-scope read --issuer <k8s-oidc-issuer-url> --audience westyx-nexus --subject system:serviceaccount:staging:payments-sa",
			wantMigrationCmd:   "westyx service auth-migration start payments --env staging --target wif",
		},
		{
			name: "eso-bridge wif without env omits --env and sets read scope",
			opts: cmd.K8sInitOpts{
				Service:   "payments",
				Mode:      "eso-bridge",
				Namespace: "apps",
			},
			wantTrustPolicyCmd: "westyx wif trust-policy create --service payments --provider kubernetes --permission-scope read --issuer <k8s-oidc-issuer-url> --audience westyx-nexus --subject system:serviceaccount:apps:payments-sa",
			wantMigrationCmd:   "westyx service auth-migration start payments --target wif",
			wantNoEnvFlag:      true,
		},
		{
			name: "eso-bridge wif with env includes --env in both hints",
			opts: cmd.K8sInitOpts{
				Service:   "payments",
				Env:       "production",
				Mode:      "eso-bridge",
				Namespace: "apps",
			},
			wantTrustPolicyCmd: "westyx wif trust-policy create --service payments --env production --provider kubernetes --permission-scope read --issuer <k8s-oidc-issuer-url> --audience westyx-nexus --subject system:serviceaccount:apps:payments-sa",
			wantMigrationCmd:   "westyx service auth-migration start payments --env production --target wif",
		},
		{
			name: "whitespace-only env is omitted",
			opts: cmd.K8sInitOpts{
				Service:   "payments",
				Env:       "   ",
				Mode:      "operator",
				Namespace: "default",
			},
			wantTrustPolicyCmd: "westyx wif trust-policy create --service payments --provider kubernetes --permission-scope read --issuer <k8s-oidc-issuer-url> --audience westyx-nexus --subject system:serviceaccount:default:payments-sa",
			wantMigrationCmd:   "westyx service auth-migration start payments --target wif",
			wantNoEnvFlag:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out, errOut bytes.Buffer
			env := &cmd.Env{ProjectID: "proj-1", Out: &out, Err: &errOut}
			fake := &fakeK8sServiceAPI{svc: backendSvc}

			err := cmd.RunK8sInit(context.Background(), env, fake, tt.opts)
			require.NoError(t, err)
			assert.Contains(t, errOut.String(), tt.wantTrustPolicyCmd)
			assert.Contains(t, errOut.String(), tt.wantMigrationCmd)
			if tt.wantNoEnvFlag {
				assert.NotContains(t, errOut.String(), " --env ")
			}
		})
	}
}

func TestRunK8sInit_ValidationRejections(t *testing.T) {
	validSvc := api.Service{
		ID:       "svc-1",
		Name:     "payments",
		Slug:     "payments",
		Kind:     "backend",
		Endpoint: "https://payments.nexus.westyx.cloud",
	}

	tests := []struct {
		name string
		svc  api.Service
		opts cmd.K8sInitOpts
	}{
		{
			name: "neither service nor service-url",
			svc:  validSvc,
			opts: cmd.K8sInitOpts{Mode: "operator"},
		},
		{
			name: "both service and service-url",
			svc:  validSvc,
			opts: cmd.K8sInitOpts{Service: "payments", ServiceURL: "https://payments.nexus.westyx.cloud"},
		},
		{
			name: "non-backend service rejected",
			svc:  api.Service{ID: "svc-2", Name: "web", Kind: "frontend", Endpoint: "https://web.nexus.westyx.cloud"},
			opts: cmd.K8sInitOpts{Service: "web"},
		},
		{
			name: "umbrella service rejected",
			svc:  api.Service{ID: "svc-3", Name: "shared", Kind: "backend", IsUmbrella: true, Endpoint: "https://shared.nexus.westyx.cloud"},
			opts: cmd.K8sInitOpts{Service: "shared"},
		},
		{
			name: "empty service endpoint rejected",
			svc:  api.Service{ID: "svc-4", Name: "noep", Kind: "backend", Endpoint: ""},
			opts: cmd.K8sInitOpts{Service: "noep"},
		},
		{
			name: "non-https service-url rejected",
			svc:  validSvc,
			opts: cmd.K8sInitOpts{ServiceURL: "http://payments.nexus.westyx.cloud"},
		},
		{
			name: "invalid namespace DNS label rejected",
			svc:  validSvc,
			opts: cmd.K8sInitOpts{ServiceURL: "https://payments.nexus.westyx.cloud", Namespace: "Prod_NS"},
		},
		{
			name: "invalid target-secret DNS subdomain rejected",
			svc:  validSvc,
			opts: cmd.K8sInitOpts{ServiceURL: "https://payments.nexus.westyx.cloud", TargetSecret: "BAD_SECRET"},
		},
		{
			name: "target-configmap rejected in eso-webhook mode",
			svc:  validSvc,
			opts: cmd.K8sInitOpts{ServiceURL: "https://payments.nexus.westyx.cloud", Mode: "eso-webhook", TargetConfigMap: "cfg"},
		},
		{
			name: "rollout-deployment rejected in eso-bridge mode",
			svc:  validSvc,
			opts: cmd.K8sInitOpts{ServiceURL: "https://payments.nexus.westyx.cloud", Mode: "eso-bridge", RolloutDeployment: "app"},
		},
		{
			name: "invalid refresh-interval syntax rejected",
			svc:  validSvc,
			opts: cmd.K8sInitOpts{ServiceURL: "https://payments.nexus.westyx.cloud", Mode: "operator", RefreshInterval: "not-a-duration"},
		},
		{
			name: "zero refresh-interval rejected",
			svc:  validSvc,
			opts: cmd.K8sInitOpts{ServiceURL: "https://payments.nexus.westyx.cloud", Mode: "eso-webhook", RefreshInterval: "0s"},
		},
		{
			name: "negative refresh-interval rejected",
			svc:  validSvc,
			opts: cmd.K8sInitOpts{ServiceURL: "https://payments.nexus.westyx.cloud", Mode: "eso-bridge", RefreshInterval: "-1m"},
		},
		{
			name: "operator refresh-interval below 30s rejected",
			svc:  validSvc,
			opts: cmd.K8sInitOpts{ServiceURL: "https://payments.nexus.westyx.cloud", Mode: "operator", RefreshInterval: "29s"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			env := &cmd.Env{ProjectID: "proj-1", Out: &out, Err: &errOut}
			fake := &fakeK8sServiceAPI{svc: tt.svc}

			err := cmd.RunK8sInit(context.Background(), env, fake, tt.opts)
			var cliErr *clierror.CLIError
			require.True(t, errors.As(err, &cliErr), "expected CLIError, got: %v", err)
			assert.Equal(t, 2, cliErr.Code)
		})
	}
}

func TestRunK8sInit_OutputFileExclusiveAndForce(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "manifests.yaml")

	var out, errOut bytes.Buffer
	env := &cmd.Env{Out: &out, Err: &errOut}
	opts := cmd.K8sInitOpts{
		ServiceURL: "https://payments.nexus.westyx.cloud",
		Mode:       "operator",
		Auth:       "api-key",
		OutputFile: outPath,
	}

	require.NoError(t, cmd.RunK8sInit(context.Background(), env, nil, opts))
	info, err := os.Stat(outPath)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	content, err := os.ReadFile(outPath)
	require.NoError(t, err)
	assert.Equal(t, goldenOperatorAPIKey, string(content))

	// Second write without --force must fail via O_EXCL.
	err = cmd.RunK8sInit(context.Background(), env, nil, opts)
	var cliErr *clierror.CLIError
	require.True(t, errors.As(err, &cliErr), "expected ErrUsage on existing file, got: %v", err)
	assert.Equal(t, 2, cliErr.Code)

	// With --force, overwrite succeeds.
	opts.Force = true
	opts.Mode = "eso-webhook"
	require.NoError(t, cmd.RunK8sInit(context.Background(), env, nil, opts))
	overwritten, err := os.ReadFile(outPath)
	require.NoError(t, err)
	assert.Equal(t, goldenESOWebhook, string(overwritten))
}
