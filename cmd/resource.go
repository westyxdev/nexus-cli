package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/output"
)

// errNoActiveProject is the usage error for any command that requires
// env.ProjectID to be set.
const errNoActiveProject = "no active project (run 'westyx project set' or pass --project)"

// resourceKind describes one of the three resource types the v0.5.0 granular
// CRUD commands operate on. The cross-kind differences are small and local:
// apiPath drives the URL segment for list/get, and masked controls table redaction.
type resourceKind struct {
	name    string // "secret", "config", or "flag"
	apiPath string // URL segment for list/get: "secrets", "configs", "flags"
	masked  bool   // mask the value in table output (secrets only)
	// set performs a blind upsert for this kind and returns the outcome word
	// for the success line ("created", "updated", "set (new version)"). It
	// depends only on the write seam - a set strategy cannot read.
	set func(ctx context.Context, w ResourceWriter, svcID string, args ResourceSetArgs) (string, error)
	del func(ctx context.Context, d ResourceDeleter, svcID, key string, version *int) error
}

var (
	secretKind = resourceKind{name: "secret", apiPath: "secrets", masked: true, set: setSecret, del: deleteSecret}
	configKind = resourceKind{name: "config", apiPath: "configs", masked: false, set: setConfig, del: deleteConfig}
	flagKind   = resourceKind{name: "flag", apiPath: "flags", masked: false, set: setFlag, del: deleteFlag}
)

// ResourceReader is the read seam shared by get, list, and service resolution.
type ResourceReader interface {
	ListServices(ctx context.Context, projectID, environment string) ([]api.Service, error)
	ListResources(ctx context.Context, serviceID, kindPath string) ([]api.Resource, error)
	GetService(ctx context.Context, idOrName, projectID, environment string) (api.Service, error)
}

// ResourceWriter is the write seam used by the set strategies.
type ResourceWriter interface {
	CreateSecret(ctx context.Context, serviceID, key, value string) error
	CreateSecretWithType(ctx context.Context, serviceID, key, value, secretType string) error
	CreateSecretWithOptions(ctx context.Context, serviceID, key, value, secretType string, metadata map[string]any) error
	CreateConfig(ctx context.Context, serviceID, key, value string) error
	CreateConfigJSON(ctx context.Context, serviceID, key string, value json.RawMessage) error
	UpdateConfig(ctx context.Context, serviceID, key, value string) error
	UpdateConfigJSON(ctx context.Context, serviceID, key string, value json.RawMessage) error
	UpsertFlag(ctx context.Context, serviceID, key string, enabled bool) (bool, error)
}

// ResourceAPI is the read+write union for set, which resolves a service (read)
// and then writes. *api.Client satisfies all three. The split lets get/list
// depend only on ResourceReader and set strategies only on ResourceWriter.
type ResourceAPI interface {
	ResourceReader
	ResourceWriter
}

// ResourceDeleter is the read+delete seam for resource delete commands.
type ResourceDeleter interface {
	ResourceReader
	DeleteSecret(ctx context.Context, serviceID, key string, version *int) error
	DeleteConfig(ctx context.Context, serviceID, key string) error
	DeleteFlag(ctx context.Context, serviceID, key string) error
}

func deleteSecret(ctx context.Context, d ResourceDeleter, svcID, key string, version *int) error {
	return d.DeleteSecret(ctx, svcID, key, version)
}

func deleteConfig(ctx context.Context, d ResourceDeleter, svcID, key string, _ *int) error {
	return d.DeleteConfig(ctx, svcID, key)
}

func deleteFlag(ctx context.Context, d ResourceDeleter, svcID, key string, _ *int) error {
	return d.DeleteFlag(ctx, svcID, key)
}

// setSecret always creates a new secret version - secrets are versioned, so a
// set has no conflict.
func setSecret(ctx context.Context, w ResourceWriter, svcID string, args ResourceSetArgs) (string, error) {
	switch args.SecretType {
	case "", "text", "file":
	default:
		return "", clierror.ErrUsage("secret --type must be one of: text, file")
	}
	if len(args.SecretMetadata) > 0 {
		if err := w.CreateSecretWithOptions(ctx, svcID, args.Key, args.Value, args.SecretType, args.SecretMetadata); err != nil {
			return "", err
		}
		return "set (new version)", nil
	}
	if args.SecretType == "" {
		if err := w.CreateSecret(ctx, svcID, args.Key, args.Value); err != nil {
			return "", err
		}
	} else {
		if err := w.CreateSecretWithType(ctx, svcID, args.Key, args.Value, args.SecretType); err != nil {
			return "", err
		}
	}
	return "set (new version)", nil
}

// setConfig is a client-side upsert: PATCH first, POST if key doesn't exist.
func setConfig(ctx context.Context, w ResourceWriter, svcID string, args ResourceSetArgs) (string, error) {
	key, value, asJSON := args.Key, args.Value, args.JSON
	if asJSON {
		raw := strings.TrimSpace(value)
		if raw == "" || !json.Valid([]byte(raw)) {
			return "", clierror.ErrUsage("invalid JSON value for --json")
		}
		rawMsg := json.RawMessage(raw)
		err := w.UpdateConfigJSON(ctx, svcID, key, rawMsg)
		if err == nil {
			return "updated", nil
		}
		var nf *api.ErrNotFound
		if !errors.As(err, &nf) {
			return "", err
		}
		if err := w.CreateConfigJSON(ctx, svcID, key, rawMsg); err != nil {
			return "", err
		}
		return "created", nil
	}
	err := w.UpdateConfig(ctx, svcID, key, value)
	if err == nil {
		return "updated", nil
	}
	var nf *api.ErrNotFound
	if !errors.As(err, &nf) {
		return "", err
	}
	if err := w.CreateConfig(ctx, svcID, key, value); err != nil {
		return "", err
	}
	return "created", nil
}

// setFlag parses the boolean value and upserts the flag.
func setFlag(ctx context.Context, w ResourceWriter, svcID string, args ResourceSetArgs) (string, error) {
	enabled, err := parseFlagValue(args.Value)
	if err != nil {
		return "", err
	}
	created, err := w.UpsertFlag(ctx, svcID, args.Key, enabled)
	if err != nil {
		return "", err
	}
	if created {
		return "created", nil
	}
	return "updated", nil
}

// parseFlagValue accepts true/false/1/0 (case-insensitive); anything else is a
// usage error (exit 2).
func parseFlagValue(s string) (bool, error) {
	switch strings.ToLower(s) {
	case "true", "1":
		return true, nil
	case "false", "0":
		return false, nil
	default:
		return false, clierror.ErrUsage("flag value must be one of: true, false, 1, 0")
	}
}

// ResourceSetArgs identifies a single resource write: the key, the value to
// store, the target service, and the environment ("" = every environment -
// only meaningful for disambiguating a same-named service).
type ResourceSetArgs struct {
	Key            string
	Value          string
	Service        string
	Environment    string
	JSON           bool
	SecretType     string
	SecretMetadata map[string]any
}

// RunResourceSet writes a single value (blind upsert, no conflict policy - that
// is bulk dev-push-only). --service is required so a write never lands
// ambiguously. The value is never echoed.
func RunResourceSet(ctx context.Context, env *Env, rapi ResourceAPI, kind resourceKind, args ResourceSetArgs) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	if args.Service == "" {
		if _, isSingle := rapi.(singleResourceGetter); isSingle {
			args.Service = "wif-service"
		} else {
			return clierror.ErrUsage("--service is required for set (run 'westyx dev pull' or list services to see options)")
		}
	}
	svc, err := rapi.GetService(ctx, args.Service, env.ProjectID, args.Environment)
	if err != nil {
		return err
	}
	outcome, err := kind.set(ctx, rapi, svc.ID, args)
	if err != nil {
		return err
	}
	if !env.Quiet {
		fmt.Fprintf(env.Out, "✓ %s %q %s\n", kind.name, args.Key, outcome)
	}
	return nil
}

// ResourceDeleteArgs identifies a single resource delete target and gate options.
type ResourceDeleteArgs struct {
	Key         string
	Service     string
	Environment string
	Version     int
	Yes         bool
}

func resolveDeleteService(rapi ResourceDeleter, service string) (string, error) {
	if service != "" {
		return service, nil
	}
	if _, isSingle := rapi.(singleResourceGetter); isSingle {
		return "wif-service", nil
	}
	return "", clierror.ErrUsage("--service is required for delete (run 'westyx service list' to see options)")
}

func renderDeleteResult(env *Env, kind resourceKind, key string, svc api.Service, verPtr *int) error {
	if env.Quiet {
		return nil
	}
	switch env.Format {
	case "json":
		return json.NewEncoder(env.Out).Encode(struct {
			Kind        string `json:"kind"`
			Key         string `json:"key"`
			ServiceID   string `json:"service_id"`
			Service     string `json:"service"`
			Environment string `json:"environment,omitempty"`
			Version     *int   `json:"version,omitempty"`
			Deleted     bool   `json:"deleted"`
		}{
			Kind:        kind.name,
			Key:         key,
			ServiceID:   svc.ID,
			Service:     svc.Name,
			Environment: svc.Env,
			Version:     verPtr,
			Deleted:     true,
		})
	case "plain":
		fmt.Fprintln(env.Out, key)
	default:
		if verPtr != nil {
			fmt.Fprintf(env.Out, "✓ %s %q (version %d) deleted from %s.\n", kind.name, key, *verPtr, svc.Name)
		} else {
			fmt.Fprintf(env.Out, "✓ %s %q deleted from %s.\n", kind.name, key, svc.Name)
		}
	}
	return nil
}

// RunResourceDelete deletes a single secret, config, or flag from a resolved
// service behind a confirmation gate (refusing non-TTY without --yes).
func RunResourceDelete(ctx context.Context, env *Env, rapi ResourceDeleter, kind resourceKind, args ResourceDeleteArgs) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	svcArg, err := resolveDeleteService(rapi, args.Service)
	if err != nil {
		return err
	}
	args.Service = svcArg
	if args.Version < 0 {
		return clierror.ErrUsage("--version must be a positive integer")
	}

	svc, err := rapi.GetService(ctx, args.Service, env.ProjectID, args.Environment)
	if err != nil {
		return err
	}

	prompt := fmt.Sprintf("Delete %s %q from service %s?", kind.name, args.Key, svc.Name)
	noTTYReason := fmt.Sprintf("Refusing to delete %s %q from service %s without --yes.", kind.name, args.Key, svc.Name)
	var verPtr *int
	if kind.name == "secret" && args.Version > 0 {
		v := args.Version
		verPtr = &v
		prompt = fmt.Sprintf("Delete secret %q (version %d) from service %s?", args.Key, v, svc.Name)
		noTTYReason = fmt.Sprintf("Refusing to delete secret %q (version %d) from service %s without --yes.", args.Key, v, svc.Name)
	}

	promptOut := env.Out
	if env.Format == "json" && env.Err != nil {
		promptOut = env.Err
	}
	proceed, gerr := Gate(env.In, promptOut, GateOpts{
		Yes:         args.Yes,
		Default:     false,
		Prompt:      prompt,
		NoTTYReason: noTTYReason,
	})
	if gerr != nil || !proceed {
		return gerr
	}

	if err := kind.del(ctx, rapi, svc.ID, args.Key, verPtr); err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	return renderDeleteResult(env, kind, args.Key, svc, verPtr)
}

// resolveTargetServices returns the services a verb should operate over: the
// single named service when service != "", otherwise every non-umbrella
// service in the project (umbrellas have no resources of their own).
// environment narrows a name lookup to one environment - the mechanism for
// disambiguating a same-named service that exists once per environment.
func resolveTargetServices(ctx context.Context, env *Env, rapi ResourceReader, service, environment string) ([]api.Service, error) {
	if env.ProjectID == "" {
		return nil, clierror.ErrUsage(errNoActiveProject)
	}
	if service != "" {
		svc, err := rapi.GetService(ctx, service, env.ProjectID, environment)
		if err != nil {
			return nil, err
		}
		return []api.Service{svc}, nil
	}
	all, err := rapi.ListServices(ctx, env.ProjectID, environment)
	if err != nil {
		return nil, err
	}
	var targets []api.Service
	for _, s := range all {
		if !s.IsUmbrella {
			targets = append(targets, s)
		}
	}
	return targets, nil
}

// RunResourceList lists all values of the given kind, aggregated across the
// project's services (or scoped to one with --service). Reads are online-only
// (ADR-0010). The SERVICE column is always present for a stable shape.
func RunResourceList(ctx context.Context, env *Env, rapi ResourceReader, kind resourceKind, service, environment string) error {
	targets, err := resolveTargetServices(ctx, env, rapi, service, environment)
	if err != nil {
		return err
	}

	rows := []output.ResourceRow{}
	for _, svc := range targets {
		res, err := rapi.ListResources(ctx, svc.ID, kind.apiPath)
		if err != nil {
			return err
		}
		for _, r := range res {
			if r.Kind == kind.name {
				r.Environment = svc.Env
				rows = append(rows, output.ResourceRow{Resource: r, ServiceName: svc.Name, Masked: kind.masked})
			}
		}
	}
	return output.Print(env.Out, "SERVICE\tENVIRONMENT\tKEY\tVALUE", rows, env.Format, "")
}

// singleResourceGetter is implemented by CI/CD WIF ServiceClient so single-key reads
// fetch only the requested key rather than listing and downloading every secret.
type singleResourceGetter interface {
	GetResource(ctx context.Context, serviceID, kindPath, key string) (api.Resource, error)
}

func findSingleResourceMatches(ctx context.Context, getter singleResourceGetter, targets []api.Service, kind resourceKind, key string) ([]api.Resource, []string, error) {
	var matches []api.Resource
	var matchedServices []string
	for _, svc := range targets {
		r, gErr := getter.GetResource(ctx, svc.ID, kind.apiPath, key)
		if gErr != nil {
			var nf *api.ErrNotFound
			if errors.As(gErr, &nf) {
				continue
			}
			return nil, nil, gErr
		}
		r.Environment = svc.Env
		matches = append(matches, r)
		matchedServices = append(matchedServices, svc.Name)
	}
	return matches, matchedServices, nil
}

func findListedResourceMatches(ctx context.Context, rapi ResourceReader, targets []api.Service, kind resourceKind, key string) ([]api.Resource, []string, error) {
	var matches []api.Resource
	var matchedServices []string
	for _, svc := range targets {
		res, err := rapi.ListResources(ctx, svc.ID, kind.apiPath)
		if err != nil {
			return nil, nil, err
		}
		for _, r := range res {
			if r.Kind == kind.name && r.Key == key {
				r.Environment = svc.Env
				matches = append(matches, r)
				matchedServices = append(matchedServices, svc.Name)
			}
		}
	}
	return matches, matchedServices, nil
}

// RunResourceGet reads a single value of the given kind. Without a service it
// fans out across the project's services; a key present in more than one
// service is an ambiguity error (exit 2). Reads are online-only (ADR-0010).
func RunResourceGet(ctx context.Context, env *Env, rapi ResourceReader, kind resourceKind, key, service, environment string) error {
	targets, err := resolveTargetServices(ctx, env, rapi, service, environment)
	if err != nil {
		return err
	}

	var matches []api.Resource
	var matchedServices []string
	if getter, ok := rapi.(singleResourceGetter); ok {
		matches, matchedServices, err = findSingleResourceMatches(ctx, getter, targets, kind, key)
	} else {
		matches, matchedServices, err = findListedResourceMatches(ctx, rapi, targets, kind, key)
	}
	if err != nil {
		return err
	}

	switch len(matches) {
	case 0:
		return fmt.Errorf("%s %q not found", kind.name, key)
	case 1:
		if matches[0].NotSet && env.Format == "plain" {
			// A script reading the value must not receive an empty line.
			return fmt.Errorf("%s %q has no value yet - set one with 'westyx %s set %s <value>'", kind.name, key, kind.name, key)
		}
		return output.PrintValue(env.Out, env.Format, matches[0], kind.masked)
	default:
		return clierror.ErrUsage(fmt.Sprintf(
			"%s %q exists in multiple services (%s) - use --service to disambiguate",
			kind.name, key, strings.Join(matchedServices, ", ")))
	}
}
