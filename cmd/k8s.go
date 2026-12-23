package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	neturl "net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"gopkg.in/yaml.v3"
)

const (
	k8sModeOperator   = "operator"
	k8sModeESOWebhook = "eso-webhook"
	k8sModeESOBridge  = "eso-bridge"

	k8sAuthWIF    = "wif"
	k8sAuthAPIKey = "api-key"

	k8sAPIVersionESO                  = "external-secrets.io/v1"
	k8sPlaceholderAPIKey              = "<replace-with-wxs-read-only-key>"
	k8sAPIKeyComment                  = "# Replace the placeholder below with a Nexus backend API key (wxs_ prefix; env-scope read-only recommended). Never commit real keys to Git.\n"
	k8sESOBridgeBaseURL               = "https://nexus-k8s-operator.nexus-system.svc:9443/v1/connections"
	k8sESOBridgeCAConfig              = "nexus-eso-bridge-ca"
	k8sESOBridgeCAKey                 = "ca.crt"
	k8sESOBridgeTLSSecret             = "nexus-eso-bridge-tls"
	k8sHintHeader                     = "Hint: Prerequisites before applying these manifests:\n"
	k8sHintCreateSAFormat             = "     kubectl -n %s create serviceaccount %s\n"
	k8sDefaultOperatorRefreshInterval = "5m"
	k8sDefaultESORefreshInterval      = "1m"
	k8sMinOperatorRefreshInterval     = 30 * time.Second
	k8sMaxSlugLen                     = 40
)

var (
	dnsLabelRe       = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
	nonDNSLabelRunRe = regexp.MustCompile(`[^a-z0-9]+`)
)

// K8sServiceAPI is the API seam used by `westyx k8s init` when resolving --service.
type K8sServiceAPI interface {
	GetService(ctx context.Context, idOrName, projectID, environment string) (api.Service, error)
}

// K8sInitOpts holds all inputs for `westyx k8s init`.
type K8sInitOpts struct {
	Service           string
	Env               string
	ServiceURL        string
	Mode              string
	Auth              string
	Namespace         string
	TargetSecret      string
	TargetConfigMap   string
	SA                string
	CallerSA          string
	TokenSecret       string
	Connection        string
	RefreshInterval   string
	RolloutDeployment string
	OutputFile        string
	Force             bool
}

type quotedString string

func (q quotedString) MarshalYAML() (any, error) {
	return &yaml.Node{
		Kind:  yaml.ScalarNode,
		Style: yaml.DoubleQuotedStyle,
		Value: string(q),
	}, nil
}

type k8sObjectMeta struct {
	Name      string            `yaml:"name"`
	Namespace string            `yaml:"namespace"`
	Labels    map[string]string `yaml:"labels,omitempty"`
}

type k8sSecretManifest struct {
	APIVersion string                  `yaml:"apiVersion"`
	Kind       string                  `yaml:"kind"`
	Metadata   k8sObjectMeta           `yaml:"metadata"`
	Type       string                  `yaml:"type"`
	StringData map[string]quotedString `yaml:"stringData"`
}

type k8sNameRef struct {
	Name string `yaml:"name"`
}

type k8sSecretKeyRef struct {
	Name string `yaml:"name"`
	Key  string `yaml:"key"`
}

type k8sWIFAuth struct {
	ServiceAccountRef k8sNameRef `yaml:"serviceAccountRef"`
}

type k8sNexusAuth struct {
	WIF             *k8sWIFAuth      `yaml:"wif,omitempty"`
	APIKeySecretRef *k8sSecretKeyRef `yaml:"apiKeySecretRef,omitempty"`
}

type k8sTargetSecret struct {
	Name              string `yaml:"name"`
	Type              string `yaml:"type"`
	DecodeBase64Files bool   `yaml:"decodeBase64Files"`
}

type k8sRolloutWorkload struct {
	Kind string `yaml:"kind"`
	Name string `yaml:"name"`
}

type k8sRollout struct {
	Enabled   bool                 `yaml:"enabled"`
	Workloads []k8sRolloutWorkload `yaml:"workloads"`
}

type k8sNexusSecretSpec struct {
	Endpoint        string          `yaml:"endpoint"`
	Auth            k8sNexusAuth    `yaml:"auth"`
	RefreshInterval string          `yaml:"refreshInterval"`
	TargetSecret    k8sTargetSecret `yaml:"targetSecret"`
	TargetConfigMap *k8sNameRef     `yaml:"targetConfigMap,omitempty"`
	Rollout         *k8sRollout     `yaml:"rollout,omitempty"`
}

type k8sNexusSecretManifest struct {
	APIVersion string             `yaml:"apiVersion"`
	Kind       string             `yaml:"kind"`
	Metadata   k8sObjectMeta      `yaml:"metadata"`
	Spec       k8sNexusSecretSpec `yaml:"spec"`
}

type k8sESOBridgeCaller struct {
	ServiceAccountName string `yaml:"serviceAccountName"`
	TokenSecretName    string `yaml:"tokenSecretName"`
}

type k8sESOBridgeSpec struct {
	AllowedCallers []k8sESOBridgeCaller `yaml:"allowedCallers"`
}

type k8sNexusConnectionSpec struct {
	Endpoint  string           `yaml:"endpoint"`
	Auth      k8sNexusAuth     `yaml:"auth"`
	ESOBridge k8sESOBridgeSpec `yaml:"esoBridge"`
}

type k8sNexusConnectionManifest struct {
	APIVersion string                 `yaml:"apiVersion"`
	Kind       string                 `yaml:"kind"`
	Metadata   k8sObjectMeta          `yaml:"metadata"`
	Spec       k8sNexusConnectionSpec `yaml:"spec"`
}

type k8sWebhookResult struct {
	JSONPath quotedString `yaml:"jsonPath"`
}

type k8sWebhookCAProvider struct {
	Type string `yaml:"type"`
	Name string `yaml:"name"`
	Key  string `yaml:"key"`
}

type k8sWebhookSecret struct {
	Name      string          `yaml:"name"`
	SecretRef k8sSecretKeyRef `yaml:"secretRef"`
}

type k8sWebhookProvider struct {
	URL        quotedString            `yaml:"url"`
	Method     string                  `yaml:"method"`
	Result     k8sWebhookResult        `yaml:"result"`
	CAProvider *k8sWebhookCAProvider   `yaml:"caProvider,omitempty"`
	Headers    map[string]quotedString `yaml:"headers"`
	Secrets    []k8sWebhookSecret      `yaml:"secrets"`
}

type k8sSecretStoreProvider struct {
	Webhook k8sWebhookProvider `yaml:"webhook"`
}

type k8sSecretStoreSpec struct {
	Provider k8sSecretStoreProvider `yaml:"provider"`
}

type k8sSecretStoreManifest struct {
	APIVersion string             `yaml:"apiVersion"`
	Kind       string             `yaml:"kind"`
	Metadata   k8sObjectMeta      `yaml:"metadata"`
	Spec       k8sSecretStoreSpec `yaml:"spec"`
}

type k8sSecretStoreRef struct {
	Name string `yaml:"name"`
	Kind string `yaml:"kind"`
}

type k8sExternalSecretTarget struct {
	Name           string `yaml:"name"`
	CreationPolicy string `yaml:"creationPolicy"`
}

type k8sExternalSecretExtract struct {
	Key string `yaml:"key"`
}

type k8sExternalSecretDataFrom struct {
	Extract k8sExternalSecretExtract `yaml:"extract"`
}

type k8sExternalSecretSpec struct {
	RefreshInterval string                      `yaml:"refreshInterval"`
	SecretStoreRef  k8sSecretStoreRef           `yaml:"secretStoreRef"`
	Target          k8sExternalSecretTarget     `yaml:"target"`
	DataFrom        []k8sExternalSecretDataFrom `yaml:"dataFrom"`
}

type k8sExternalSecretManifest struct {
	APIVersion string                `yaml:"apiVersion"`
	Kind       string                `yaml:"kind"`
	Metadata   k8sObjectMeta         `yaml:"metadata"`
	Spec       k8sExternalSecretSpec `yaml:"spec"`
}

type k8sYAMLDoc struct {
	headerComment string
	manifest      any
}

var k8sCmd = &cobra.Command{
	Use:     "k8s",
	Aliases: []string{"gitops"},
	Short:   "Kubernetes and GitOps manifest helpers",
}

var k8sInitCmd = &cobra.Command{
	Use:   "init",
	Short: "Generate declarative GitOps YAML manifests for a Nexus backend service",
	Args:  noArgs(""),
	RunE: func(cmd *cobra.Command, _ []string) error {
		opts := readK8sInitOpts(cmd)
		var env *Env
		var svcAPI K8sServiceAPI
		if opts.Service != "" {
			var err error
			env, err = newEnv(cmd)
			if err != nil {
				return err
			}
			opts.Env = env.Environment
			noticeIfDefaultEnvironmentForArg(env, opts.Service)
			svcAPI = env.Client
		} else {
			quiet, _ := cmd.Flags().GetBool("quiet")
			env = &Env{
				Quiet: quiet,
				Out:   cmd.OutOrStdout(),
				Err:   cmd.ErrOrStderr(),
			}
		}
		return RunK8sInit(cmd.Context(), env, svcAPI, opts)
	},
}

func readK8sInitOpts(cmd *cobra.Command) K8sInitOpts {
	service, _ := cmd.Flags().GetString("service")
	envFlag, _ := cmd.Flags().GetString("env")
	serviceURL, _ := cmd.Flags().GetString("service-url")
	mode, _ := cmd.Flags().GetString("mode")
	authMode, _ := cmd.Flags().GetString("auth")
	namespace, _ := cmd.Flags().GetString("namespace")
	targetSecret, _ := cmd.Flags().GetString("target-secret")
	targetConfigMap, _ := cmd.Flags().GetString("target-configmap")
	sa, _ := cmd.Flags().GetString("sa")
	callerSA, _ := cmd.Flags().GetString("caller-sa")
	tokenSecret, _ := cmd.Flags().GetString("token-secret")
	connection, _ := cmd.Flags().GetString("connection")
	refreshInterval, _ := cmd.Flags().GetString("refresh-interval")
	rolloutDeployment, _ := cmd.Flags().GetString("rollout-deployment")
	outputFile, _ := cmd.Flags().GetString("output-file")
	force, _ := cmd.Flags().GetBool("force")

	return K8sInitOpts{
		Service:           strings.TrimSpace(service),
		Env:               strings.TrimSpace(envFlag),
		ServiceURL:        strings.TrimSpace(serviceURL),
		Mode:              strings.TrimSpace(mode),
		Auth:              strings.TrimSpace(authMode),
		Namespace:         strings.TrimSpace(namespace),
		TargetSecret:      strings.TrimSpace(targetSecret),
		TargetConfigMap:   strings.TrimSpace(targetConfigMap),
		SA:                strings.TrimSpace(sa),
		CallerSA:          strings.TrimSpace(callerSA),
		TokenSecret:       strings.TrimSpace(tokenSecret),
		Connection:        strings.TrimSpace(connection),
		RefreshInterval:   strings.TrimSpace(refreshInterval),
		RolloutDeployment: strings.TrimSpace(rolloutDeployment),
		OutputFile:        strings.TrimSpace(outputFile),
		Force:             force,
	}
}

type resolvedK8sConfig struct {
	serviceLabel      string
	env               string
	endpoint          string
	slug              string
	mode              string
	auth              string
	namespace         string
	targetSecret      string
	targetConfigMap   string
	sa                string
	callerSA          string
	tokenSecret       string
	connection        string
	refreshInterval   string
	rolloutDeployment string
}

// RunK8sInit validates inputs, resolves the target backend service, renders declarative YAML, and writes it to stdout or a file.
func RunK8sInit(ctx context.Context, env *Env, svcAPI K8sServiceAPI, opts K8sInitOpts) error {
	cfg, err := resolveK8sConfig(ctx, env, svcAPI, opts)
	if err != nil {
		return err
	}

	rendered, err := renderK8sManifests(cfg)
	if err != nil {
		return err
	}

	if opts.OutputFile != "" {
		if err := writeK8sOutputFile(opts.OutputFile, rendered, opts.Force); err != nil {
			return err
		}
		if !env.Quiet && env.Err != nil {
			fmt.Fprintf(env.Err, "Wrote Kubernetes manifests to %s\n", opts.OutputFile)
		}
	} else {
		if _, err := io.WriteString(env.Out, rendered); err != nil {
			return err
		}
	}

	if !env.Quiet && env.Err != nil {
		writeK8sInitHints(env.Err, cfg)
	}
	return nil
}

func writeK8sInitHints(w io.Writer, cfg resolvedK8sConfig) {
	serviceArg := defaultIfEmpty(cfg.serviceLabel, "<service-id-or-name>")

	var steps []string
	switch cfg.mode {
	case k8sModeOperator:
		if cfg.auth != k8sAuthWIF {
			return
		}
		steps = []string{
			fmt.Sprintf(
				"Ensure ServiceAccount %q exists in namespace %q:\n"+k8sHintCreateSAFormat,
				cfg.sa,
				cfg.namespace,
				cfg.namespace,
				cfg.sa,
			),
			k8sWIFTrustPolicyHint(serviceArg, cfg.env, cfg.namespace, cfg.sa),
			k8sWIFAuthMigrationHint(serviceArg, cfg.env),
		}
	case k8sModeESOBridge:
		if cfg.auth == k8sAuthWIF {
			steps = []string{
				fmt.Sprintf(
					"Ensure both ServiceAccounts exist in namespace %q (WIF identity %q and ESO caller %q):\n"+
						k8sHintCreateSAFormat+
						k8sHintCreateSAFormat,
					cfg.namespace, cfg.sa, cfg.callerSA,
					cfg.namespace, cfg.sa,
					cfg.namespace, cfg.callerSA,
				),
				k8sESOBridgeHelmHint(cfg.namespace),
				k8sWIFTrustPolicyHint(serviceArg, cfg.env, cfg.namespace, cfg.sa),
				k8sWIFAuthMigrationHint(serviceArg, cfg.env),
				k8sESOBridgeMigrationHint(),
			}
		} else {
			steps = []string{
				fmt.Sprintf("Ensure ESO caller ServiceAccount %q exists in namespace %q:\n"+k8sHintCreateSAFormat,
					cfg.callerSA, cfg.namespace, cfg.namespace, cfg.callerSA),
				k8sESOBridgeHelmHint(cfg.namespace),
				k8sESOBridgeMigrationHint(),
			}
		}
	default:
		return
	}

	fmt.Fprint(w, k8sHintHeader)
	for i, step := range steps {
		fmt.Fprintf(w, "  %d. %s", i+1, step)
	}
}

func k8sESOBridgeHelmHint(namespace string) string {
	return fmt.Sprintf(
		"Enable the operator ESO bridge in Helm (--set mode=all --set esoBridge.enabled=true --set esoBridge.tlsSecretName=%s, or mode=eso-bridge for bridge-only), and publish the CA bundle in ConfigMap %q (key %q) in namespace %q.\n",
		k8sESOBridgeTLSSecret, k8sESOBridgeCAConfig, k8sESOBridgeCAKey, namespace,
	)
}

func k8sEnvFlagFragment(envName string) string {
	if envName == "" {
		return ""
	}
	return " --env " + envName
}

func k8sWIFTrustPolicyHint(serviceArg, envName, namespace, sa string) string {
	return fmt.Sprintf(
		"Create the Kubernetes WIF trust policy FIRST (required before starting WIF migration):\n"+
			"     westyx wif trust-policy create --service %s%s --provider kubernetes --permission-scope read --issuer <k8s-oidc-issuer-url> --audience westyx-nexus --subject system:serviceaccount:%s:%s\n",
		serviceArg,
		k8sEnvFlagFragment(envName),
		namespace,
		sa,
	)
}

func k8sWIFAuthMigrationHint(serviceArg, envName string) string {
	return fmt.Sprintf(
		"If the service currently uses API keys, start WIF migration after the trust policy exists:\n"+
			"     westyx service auth-migration start %s%s --target wif\n",
		serviceArg,
		k8sEnvFlagFragment(envName),
	)
}

func k8sESOBridgeMigrationHint() string {
	return "If migrating from eso-webhook in the same namespace, pass a distinct --target-secret for side-by-side cutover or delete the old ExternalSecret first so creationPolicy: Owner does not conflict.\n"
}

func resolveK8sConfig(ctx context.Context, env *Env, svcAPI K8sServiceAPI, opts K8sInitOpts) (resolvedK8sConfig, error) {
	service := strings.TrimSpace(opts.Service)
	serviceURL := strings.TrimSpace(opts.ServiceURL)
	if service != "" && serviceURL != "" {
		return resolvedK8sConfig{}, clierror.ErrUsage("--service and --service-url are mutually exclusive")
	}
	if service == "" && serviceURL == "" {
		return resolvedK8sConfig{}, clierror.ErrUsage("specify --service <id|name> or --service-url <https-url>")
	}

	mode, authMode, err := resolveK8sModeAndAuth(env, opts.Mode, opts.Auth)
	if err != nil {
		return resolvedK8sConfig{}, err
	}

	targetConfigMap := strings.TrimSpace(opts.TargetConfigMap)
	rolloutDeployment := strings.TrimSpace(opts.RolloutDeployment)
	if err := validateOperatorOnlyFlags(mode, targetConfigMap, rolloutDeployment); err != nil {
		return resolvedK8sConfig{}, err
	}

	refreshInterval, err := resolveK8sRefreshInterval(mode, opts.RefreshInterval)
	if err != nil {
		return resolvedK8sConfig{}, err
	}

	envName := strings.TrimSpace(opts.Env)
	endpoint, slug, serviceLabel, err := resolveK8sServiceEndpoint(ctx, env, svcAPI, service, envName, serviceURL)
	if err != nil {
		return resolvedK8sConfig{}, err
	}

	cfg := resolvedK8sConfig{
		serviceLabel:      serviceLabel,
		env:               envName,
		endpoint:          endpoint,
		slug:              slug,
		mode:              mode,
		auth:              authMode,
		namespace:         defaultIfEmpty(strings.TrimSpace(opts.Namespace), "default"),
		targetSecret:      defaultIfEmpty(strings.TrimSpace(opts.TargetSecret), slug+"-secrets"),
		targetConfigMap:   targetConfigMap,
		sa:                defaultIfEmpty(strings.TrimSpace(opts.SA), slug+"-sa"),
		callerSA:          defaultIfEmpty(strings.TrimSpace(opts.CallerSA), slug+"-eso-sa"),
		tokenSecret:       defaultIfEmpty(strings.TrimSpace(opts.TokenSecret), slug+"-eso-bridge-token"),
		connection:        defaultIfEmpty(strings.TrimSpace(opts.Connection), slug+"-conn"),
		refreshInterval:   refreshInterval,
		rolloutDeployment: rolloutDeployment,
	}
	if err := validateK8sResourceNames(cfg); err != nil {
		return resolvedK8sConfig{}, err
	}
	return cfg, nil
}

func resolveK8sModeAndAuth(env *Env, rawMode, rawAuth string) (string, string, error) {
	mode := defaultIfEmpty(strings.TrimSpace(rawMode), k8sModeOperator)
	switch mode {
	case k8sModeOperator, k8sModeESOWebhook, k8sModeESOBridge:
	default:
		return "", "", clierror.ErrUsage(fmt.Sprintf("invalid --mode %q: must be one of operator, eso-webhook, eso-bridge", mode))
	}

	authMode := strings.TrimSpace(rawAuth)
	if authMode != "" && authMode != k8sAuthWIF && authMode != k8sAuthAPIKey {
		return "", "", clierror.ErrUsage(fmt.Sprintf("invalid --auth %q: must be wif or api-key", authMode))
	}
	if mode == k8sModeESOWebhook {
		if authMode == k8sAuthWIF && env != nil && !env.Quiet && env.Err != nil {
			fmt.Fprintln(env.Err, "Note: --mode eso-webhook requires API key authentication; using --auth api-key.")
		}
		return mode, k8sAuthAPIKey, nil
	}
	return mode, defaultIfEmpty(authMode, k8sAuthWIF), nil
}

func validateOperatorOnlyFlags(mode, targetConfigMap, rolloutDeployment string) error {
	if mode == k8sModeOperator {
		return nil
	}
	if targetConfigMap != "" {
		return clierror.ErrUsage("--target-configmap is only supported with --mode operator")
	}
	if rolloutDeployment != "" {
		return clierror.ErrUsage("--rollout-deployment is only supported with --mode operator")
	}
	return nil
}

func resolveK8sRefreshInterval(mode, raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		if mode == k8sModeOperator {
			return k8sDefaultOperatorRefreshInterval, nil
		}
		return k8sDefaultESORefreshInterval, nil
	}

	d, err := time.ParseDuration(trimmed)
	if err != nil {
		return "", clierror.ErrUsage(fmt.Sprintf("invalid --refresh-interval %q: must be a valid positive Go duration (e.g. 30s, 1m, 5m)", trimmed))
	}
	if d <= 0 {
		return "", clierror.ErrUsage(fmt.Sprintf("invalid --refresh-interval %q: must be greater than zero", trimmed))
	}
	if mode == k8sModeOperator && d < k8sMinOperatorRefreshInterval {
		return "", clierror.ErrUsage(fmt.Sprintf("invalid --refresh-interval %q: operator mode requires at least %s", trimmed, k8sMinOperatorRefreshInterval))
	}
	return trimmed, nil
}

func validateK8sResourceNames(cfg resolvedK8sConfig) error {
	if err := validateDNSLabel(cfg.namespace, "--namespace"); err != nil {
		return err
	}
	subdomainChecks := []struct {
		val  string
		flag string
	}{
		{cfg.targetSecret, "--target-secret"},
		{cfg.sa, "--sa"},
		{cfg.callerSA, "--caller-sa"},
		{cfg.tokenSecret, "--token-secret"},
		{cfg.connection, "--connection"},
	}
	if cfg.targetConfigMap != "" {
		subdomainChecks = append(subdomainChecks, struct{ val, flag string }{cfg.targetConfigMap, "--target-configmap"})
	}
	if cfg.rolloutDeployment != "" {
		subdomainChecks = append(subdomainChecks, struct{ val, flag string }{cfg.rolloutDeployment, "--rollout-deployment"})
	}
	for _, chk := range subdomainChecks {
		if err := validateDNSSubdomain(chk.val, chk.flag); err != nil {
			return err
		}
	}
	return nil
}

func resolveK8sServiceEndpoint(
	ctx context.Context,
	env *Env,
	svcAPI K8sServiceAPI,
	service string,
	environment string,
	serviceURL string,
) (string, string, string, error) {
	if serviceURL != "" {
		if err := validateHTTPSURL(serviceURL, "--service-url"); err != nil {
			return "", "", "", err
		}
		trimmed := strings.TrimRight(serviceURL, "/")
		parsed, _ := neturl.Parse(trimmed)
		hostLabel := strings.Split(parsed.Hostname(), ".")[0]
		return trimmed, deriveK8sSlug(hostLabel), "", nil
	}

	if env == nil || env.ProjectID == "" {
		return "", "", "", clierror.ErrUsage(errNoActiveProject)
	}
	if svcAPI == nil {
		return "", "", "", clierror.ErrUsage("service API client is not configured")
	}
	svc, err := svcAPI.GetService(ctx, service, env.ProjectID, environment)
	if err != nil {
		return "", "", "", err
	}
	if svc.Kind != "backend" {
		return "", "", "", clierror.ErrUsage(fmt.Sprintf("service %q has kind %q: only backend services are supported for Kubernetes GitOps sync", svc.Name, svc.Kind))
	}
	if svc.IsUmbrella {
		return "", "", "", clierror.ErrUsage(fmt.Sprintf("service %q is an umbrella service: select a concrete backend service instead", svc.Name))
	}
	ep := strings.TrimSpace(svc.Endpoint)
	if ep == "" {
		return "", "", "", clierror.ErrUsage(fmt.Sprintf("service %q has no endpoint URL configured", svc.Name))
	}
	if err := validateHTTPSURL(ep, "service endpoint"); err != nil {
		return "", "", "", err
	}
	ep = strings.TrimRight(ep, "/")
	slugSource := svc.Slug
	if strings.TrimSpace(slugSource) == "" {
		slugSource = svc.Name
	}
	label := svc.Name
	if label == "" {
		label = svc.ID
	}
	return ep, deriveK8sSlug(slugSource), label, nil
}

func renderK8sManifests(cfg resolvedK8sConfig) (string, error) {
	var docs []k8sYAMLDoc
	switch cfg.mode {
	case k8sModeOperator:
		docs = buildOperatorManifests(cfg)
	case k8sModeESOWebhook:
		docs = buildESOWebhookManifests(cfg)
	case k8sModeESOBridge:
		docs = buildESOBridgeManifests(cfg)
	default:
		return "", clierror.ErrUsage(fmt.Sprintf("unsupported mode %q", cfg.mode))
	}

	var out strings.Builder
	for i, doc := range docs {
		if i > 0 {
			out.WriteString("---\n")
		}
		if doc.headerComment != "" {
			out.WriteString(doc.headerComment)
		}
		var buf bytes.Buffer
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		if err := enc.Encode(doc.manifest); err != nil {
			_ = enc.Close()
			return "", fmt.Errorf("encode YAML manifest: %w", err)
		}
		if err := enc.Close(); err != nil {
			return "", fmt.Errorf("finalize YAML manifest: %w", err)
		}
		out.WriteString(buf.String())
	}
	return out.String(), nil
}

func buildNexusAuthAndSecret(cfg resolvedK8sConfig) (k8sNexusAuth, *k8sYAMLDoc) {
	if cfg.auth == k8sAuthAPIKey {
		secretName := cfg.slug + "-nexus-api-key"
		doc := &k8sYAMLDoc{
			headerComment: k8sAPIKeyComment,
			manifest: k8sSecretManifest{
				APIVersion: "v1",
				Kind:       "Secret",
				Metadata: k8sObjectMeta{
					Name:      secretName,
					Namespace: cfg.namespace,
					Labels: map[string]string{
						"nexus.westyx.dev/type": k8sAuthAPIKey,
					},
				},
				Type: "Opaque",
				StringData: map[string]quotedString{
					k8sAuthAPIKey: quotedString(k8sPlaceholderAPIKey),
				},
			},
		}
		return k8sNexusAuth{
			APIKeySecretRef: &k8sSecretKeyRef{
				Name: secretName,
				Key:  k8sAuthAPIKey,
			},
		}, doc
	}
	return k8sNexusAuth{
		WIF: &k8sWIFAuth{
			ServiceAccountRef: k8sNameRef{Name: cfg.sa},
		},
	}, nil
}

func buildOperatorManifests(cfg resolvedK8sConfig) []k8sYAMLDoc {
	auth, secretDoc := buildNexusAuthAndSecret(cfg)
	docs := make([]k8sYAMLDoc, 0, 2)
	if secretDoc != nil {
		docs = append(docs, *secretDoc)
	}

	spec := k8sNexusSecretSpec{
		Endpoint:        cfg.endpoint,
		Auth:            auth,
		RefreshInterval: cfg.refreshInterval,
		TargetSecret: k8sTargetSecret{
			Name:              cfg.targetSecret,
			Type:              "Opaque",
			DecodeBase64Files: true,
		},
	}
	if cfg.targetConfigMap != "" {
		spec.TargetConfigMap = &k8sNameRef{Name: cfg.targetConfigMap}
	}
	if cfg.rolloutDeployment != "" {
		spec.Rollout = &k8sRollout{
			Enabled: true,
			Workloads: []k8sRolloutWorkload{
				{Kind: "Deployment", Name: cfg.rolloutDeployment},
			},
		}
	}

	docs = append(docs, k8sYAMLDoc{
		manifest: k8sNexusSecretManifest{
			APIVersion: "nexus.westyx.dev/v1alpha1",
			Kind:       "NexusSecret",
			Metadata: k8sObjectMeta{
				Name:      cfg.slug,
				Namespace: cfg.namespace,
			},
			Spec: spec,
		},
	})
	return docs
}

func buildESOWebhookManifests(cfg resolvedK8sConfig) []k8sYAMLDoc {
	secretName := cfg.slug + "-nexus-webhook-key"
	storeName := cfg.slug + "-webhook-store"
	externalSecretName := cfg.slug + "-webhook"

	return []k8sYAMLDoc{
		{
			headerComment: k8sAPIKeyComment,
			manifest: k8sSecretManifest{
				APIVersion: "v1",
				Kind:       "Secret",
				Metadata: k8sObjectMeta{
					Name:      secretName,
					Namespace: cfg.namespace,
					Labels: map[string]string{
						"external-secrets.io/type": "webhook",
					},
				},
				Type: "Opaque",
				StringData: map[string]quotedString{
					"apiKey": quotedString(k8sPlaceholderAPIKey),
				},
			},
		},
		{
			manifest: k8sSecretStoreManifest{
				APIVersion: k8sAPIVersionESO,
				Kind:       "SecretStore",
				Metadata: k8sObjectMeta{
					Name:      storeName,
					Namespace: cfg.namespace,
				},
				Spec: k8sSecretStoreSpec{
					Provider: k8sSecretStoreProvider{
						Webhook: k8sWebhookProvider{
							URL:    quotedString(cfg.endpoint + "/v1/sync?format=secrets_kv"),
							Method: "GET",
							Result: k8sWebhookResult{JSONPath: quotedString("$")},
							Headers: map[string]quotedString{
								"X-Nexus-API-Key": quotedString("{{ .auth.apiKey }}"),
							},
							Secrets: []k8sWebhookSecret{
								{
									Name: "auth",
									SecretRef: k8sSecretKeyRef{
										Name: secretName,
										Key:  "apiKey",
									},
								},
							},
						},
					},
				},
			},
		},
		{
			manifest: buildExternalSecretManifest(cfg, externalSecretName, storeName),
		},
	}
}

func buildESOBridgeManifests(cfg resolvedK8sConfig) []k8sYAMLDoc {
	auth, secretDoc := buildNexusAuthAndSecret(cfg)
	storeName := cfg.slug + "-bridge-store"
	externalSecretName := cfg.slug + "-bridge"

	docs := make([]k8sYAMLDoc, 0, 4)
	if secretDoc != nil {
		docs = append(docs, *secretDoc)
	}
	docs = append(docs,
		k8sYAMLDoc{
			manifest: k8sNexusConnectionManifest{
				APIVersion: "nexus.westyx.dev/v1alpha1",
				Kind:       "NexusConnection",
				Metadata: k8sObjectMeta{
					Name:      cfg.connection,
					Namespace: cfg.namespace,
				},
				Spec: k8sNexusConnectionSpec{
					Endpoint: cfg.endpoint,
					Auth:     auth,
					ESOBridge: k8sESOBridgeSpec{
						AllowedCallers: []k8sESOBridgeCaller{
							{
								ServiceAccountName: cfg.callerSA,
								TokenSecretName:    cfg.tokenSecret,
							},
						},
					},
				},
			},
		},
		k8sYAMLDoc{
			manifest: k8sSecretStoreManifest{
				APIVersion: k8sAPIVersionESO,
				Kind:       "SecretStore",
				Metadata: k8sObjectMeta{
					Name:      storeName,
					Namespace: cfg.namespace,
				},
				Spec: k8sSecretStoreSpec{
					Provider: k8sSecretStoreProvider{
						Webhook: k8sWebhookProvider{
							URL:    quotedString(fmt.Sprintf("%s/%s/secrets", k8sESOBridgeBaseURL, cfg.connection)),
							Method: "GET",
							Result: k8sWebhookResult{JSONPath: quotedString("$")},
							CAProvider: &k8sWebhookCAProvider{
								Type: "ConfigMap",
								Name: k8sESOBridgeCAConfig,
								Key:  k8sESOBridgeCAKey,
							},
							Headers: map[string]quotedString{
								"Authorization": quotedString("Bearer {{ .auth.token }}"),
							},
							Secrets: []k8sWebhookSecret{
								{
									Name: "auth",
									SecretRef: k8sSecretKeyRef{
										Name: cfg.tokenSecret,
										Key:  "token",
									},
								},
							},
						},
					},
				},
			},
		},
		k8sYAMLDoc{
			manifest: buildExternalSecretManifest(cfg, externalSecretName, storeName),
		},
	)
	return docs
}

func buildExternalSecretManifest(cfg resolvedK8sConfig, name, storeName string) k8sExternalSecretManifest {
	return k8sExternalSecretManifest{
		APIVersion: k8sAPIVersionESO,
		Kind:       "ExternalSecret",
		Metadata: k8sObjectMeta{
			Name:      name,
			Namespace: cfg.namespace,
		},
		Spec: k8sExternalSecretSpec{
			RefreshInterval: cfg.refreshInterval,
			SecretStoreRef: k8sSecretStoreRef{
				Name: storeName,
				Kind: "SecretStore",
			},
			Target: k8sExternalSecretTarget{
				Name:           cfg.targetSecret,
				CreationPolicy: "Owner",
			},
			DataFrom: []k8sExternalSecretDataFrom{
				{
					Extract: k8sExternalSecretExtract{Key: "all"},
				},
			},
		},
	}
}

func writeK8sOutputFile(path, content string, force bool) error {
	flags := os.O_CREATE | os.O_WRONLY
	if force {
		flags |= os.O_TRUNC
	} else {
		flags |= os.O_EXCL
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		if !force && errors.Is(err, os.ErrExist) {
			return clierror.ErrUsage(fmt.Sprintf("output file %q already exists (pass --force to overwrite)", path))
		}
		return fmt.Errorf("open output file %q: %w", path, err)
	}
	_, writeErr := io.WriteString(f, content)
	closeErr := f.Close()
	if writeErr != nil {
		return fmt.Errorf("write output file %q: %w", path, writeErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close output file %q: %w", path, closeErr)
	}
	return nil
}

func validateDNSLabel(val, flagName string) error {
	if !dnsLabelRe.MatchString(val) {
		return clierror.ErrUsage(fmt.Sprintf("invalid %s %q: must be a valid RFC 1123 DNS label (lowercase alphanumeric and '-', max 63 chars)", flagName, val))
	}
	return nil
}

func validateDNSSubdomain(val, flagName string) error {
	if len(val) == 0 || len(val) > 253 {
		return clierror.ErrUsage(fmt.Sprintf("invalid %s %q: must be a valid RFC 1123 DNS subdomain (1-253 chars)", flagName, val))
	}
	for _, label := range strings.Split(val, ".") {
		if !dnsLabelRe.MatchString(label) {
			return clierror.ErrUsage(fmt.Sprintf("invalid %s %q: must be a valid RFC 1123 DNS subdomain", flagName, val))
		}
	}
	return nil
}

func deriveK8sSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = nonDNSLabelRunRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > k8sMaxSlugLen {
		s = strings.TrimRight(s[:k8sMaxSlugLen], "-")
	}
	if s == "" {
		return "nexus"
	}
	return s
}

func defaultIfEmpty(val, fallback string) string {
	if val != "" {
		return val
	}
	return fallback
}

func init() {
	k8sInitCmd.Flags().String("service", "", "Target backend service ID or name")
	k8sInitCmd.Flags().String("env", "", "Disambiguate a service name that exists in multiple environments")
	k8sInitCmd.Flags().String("service-url", "", "Explicit Nexus service HTTPS endpoint URL (alternative to --service)")
	k8sInitCmd.Flags().String("mode", k8sModeOperator, "Sync mode: operator, eso-webhook, or eso-bridge")
	k8sInitCmd.Flags().String("auth", "", "Auth mode: wif (default for operator/eso-bridge) or api-key (auto-forced for eso-webhook)")
	k8sInitCmd.Flags().String("namespace", "default", "Target Kubernetes namespace (RFC 1123 DNS label)")
	k8sInitCmd.Flags().String("target-secret", "", "Target Kubernetes Secret name (default: <slug>-secrets)")
	k8sInitCmd.Flags().String("target-configmap", "", "Optional target Kubernetes ConfigMap name (operator mode only)")
	k8sInitCmd.Flags().String("sa", "", "WIF ServiceAccount name for NexusSecret / NexusConnection (default: <slug>-sa)")
	k8sInitCmd.Flags().String("caller-sa", "", "ESO caller ServiceAccount name for eso-bridge allowedCallers (default: <slug>-eso-sa)")
	k8sInitCmd.Flags().String("token-secret", "", "Operator-rotated ESO bridge token Secret name (default: <slug>-eso-bridge-token)")
	k8sInitCmd.Flags().String("connection", "", "NexusConnection name for eso-bridge (default: <slug>-conn)")
	k8sInitCmd.Flags().String("refresh-interval", "", "Sync refresh interval as a Go duration (default: 5m for operator [min 30s], 1m for ESO modes)")
	k8sInitCmd.Flags().String("rollout-deployment", "", "Optional Deployment name to annotate on secret/config changes (operator mode only)")
	k8sInitCmd.Flags().StringP("output-file", "o", "", "Write generated YAML to file instead of stdout")
	k8sInitCmd.Flags().Bool("force", false, "Allow overwriting an existing --output-file target")

	k8sCmd.AddCommand(k8sInitCmd)
	rootCmd.AddCommand(k8sCmd)
}
