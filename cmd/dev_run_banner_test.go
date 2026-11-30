package cmd

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/devcreds"
)

// bannerRun runs dev run and returns what stderr held at the moment the process started.
func bannerRun(t *testing.T, config string, runAPI DevRunAPI, override string, prepare func(*Env)) (atExec string, err error) {
	t.Helper()
	dir := t.TempDir()
	writeRunConfig(t, dir, config)
	writeRunWx(t, dir, ".wx", minimalWx)
	env := devRunEnv(t, dir)
	env.ProjectID = "p-1"
	env.Environment = "develop"
	if prepare != nil {
		prepare(env)
	}
	execFn := func(_, _ []string, _ string) error {
		atExec = env.Err.(*bytes.Buffer).String()
		return nil
	}
	err = RunDevRun(context.Background(), env, runAPI, "", override, execFn, nil)
	return atExec, err
}

func liveCredential(env *Env, t *testing.T, expires time.Time) {
	withCredential(t, env, devcreds.Entry{ServiceID: "s-1", ServiceName: "website", ProjectID: "p-1",
		Endpoint: "https://neon-ocean.westyx.dev", Token: "tok-DO-NOT-PRINT", ExpiresAt: expires})
}

const namedServiceConfig = "# workspace: tenant Gao, project example.com\n" + serviceConfig

func TestDevRunBanner_SaysWhatItStartedBeforeTheProcessRuns(t *testing.T) {
	runAPI := websiteAPI()
	runAPI.resources = map[string][]api.Resource{"s-1": {{Kind: "config", Key: "APP_ENV", Value: "production"}}}
	expires := time.Now().Add(8 * time.Hour)

	out, err := bannerRun(t, namedServiceConfig, runAPI, "", func(env *Env) { liveCredential(env, t, expires) })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{
		`westyx dev run - script "start": node server.js`,
		"project      example.com (tenant Gao) - environment develop",
		"service      website -> https://neon-ocean.westyx.dev",
		"auth         Developer WIF session, valid until " + devRunBannerTime(expires, time.Now()),
		"values       1 variable from Nexus (live)",
	}
	last := -1
	for _, line := range want {
		i := strings.Index(out, line)
		if i < 0 {
			t.Fatalf("missing %q in:\n%s", line, out)
		}
		if i < last {
			t.Errorf("%q is out of order in:\n%s", line, out)
		}
		last = i
	}
}

func TestDevRunBanner_NamesFallBackToIDs(t *testing.T) {
	out, err := bannerRun(t, minimalConfig, &fakeRunAPI{}, "", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "project      backend (tenant acme) - environment develop") {
		t.Errorf("without the name comment the ids are shown:\n%s", out)
	}
}

func TestDevRunBanner_CachedValuesSaySo(t *testing.T) {
	offline := &fakeRunAPI{err: errors.New("dial tcp: connection refused")}
	out, err := bannerRun(t, minimalConfig, offline, "", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "from .wx cache (Nexus unreachable)") {
		t.Errorf("the source must be restated in the banner:\n%s", out)
	}
}

func TestDevRunBanner_ServiceFromTheCredentialSaysSo(t *testing.T) {
	offline := &fakeRunAPI{serviceErr: errors.New("dial tcp: connection refused")}
	out, err := bannerRun(t, serviceConfig, offline, "", func(env *Env) { liveCredential(env, t, time.Now().Add(8*time.Hour)) })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "website -> https://neon-ocean.westyx.dev (from your Developer WIF credential)") {
		t.Errorf("the fallback must be visible in the banner:\n%s", out)
	}
}

func TestDevRunBanner_NoServiceNoEndpointNoAuth(t *testing.T) {
	out, err := bannerRun(t, minimalConfig, &fakeRunAPI{}, "", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "service      none - no endpoint exported") {
		t.Errorf("a script without a service says so:\n%s", out)
	}
	if strings.Contains(out, "auth ") {
		t.Errorf("no service, no session to report:\n%s", out)
	}
}

func TestDevRunBanner_OverrideIsTheCommandShown(t *testing.T) {
	out, err := bannerRun(t, minimalConfig, &fakeRunAPI{}, "dlv debug .", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, `script "start": dlv debug . (override)`) {
		t.Errorf("the banner shows the command actually run:\n%s", out)
	}
}

func TestDevRunBanner_QuietPrintsNothing(t *testing.T) {
	out, err := bannerRun(t, minimalConfig, &fakeRunAPI{}, "", func(env *Env) { env.Quiet = true })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(out, "westyx dev run -") {
		t.Errorf("--quiet suppresses the banner:\n%s", out)
	}
}

// Without --verbose the banner reports counts and places only; a value, a token
// or a variable name in terminal scrollback or a CI log is a leak.
func TestDevRunBanner_NeverPrintsValuesTokensOrNames(t *testing.T) {
	runAPI := websiteAPI()
	runAPI.resources = map[string][]api.Resource{"s-1": {
		{Kind: "secret", Key: "DB_PASSWORD_XYZ", Value: "value-DO-NOT-PRINT"},
		{Kind: "config", Key: "APP_ENV", Value: "production-DO-NOT-PRINT"},
	}}
	out, err := bannerRun(t, serviceConfig, runAPI, "", func(env *Env) { liveCredential(env, t, time.Now().Add(8*time.Hour)) })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, leak := range []string{"DO-NOT-PRINT", "DB_PASSWORD_XYZ", "APP_ENV"} {
		if strings.Contains(out, leak) {
			t.Errorf("the banner leaked %q:\n%s", leak, out)
		}
	}
	if !strings.Contains(out, "2 variables") {
		t.Errorf("the count is what the banner reports:\n%s", out)
	}
}

func TestDevRunBannerTime(t *testing.T) {
	now := time.Date(2026, 9, 30, 10, 0, 0, 0, time.Local)
	if got := devRunBannerTime(now.Add(8*time.Hour), now); got != "18:00" {
		t.Errorf("today: got %q", got)
	}
	if got := devRunBannerTime(now.Add(20*time.Hour), now); got != "2026-10-01 06:00" {
		t.Errorf("another day: got %q", got)
	}
}

func mixedResourcesAPI() *fakeRunAPI {
	runAPI := websiteAPI()
	runAPI.resources = map[string][]api.Resource{"s-1": {
		{Kind: "flag", Key: "new-checkout", Value: "true"},
		{Kind: "config", Key: "app.env", Value: "production-DO-NOT-PRINT"},
		{Kind: "secret", Key: "stripe_key", Value: "value-DO-NOT-PRINT"},
		{Kind: "secret", Key: "db_password", Value: "value-DO-NOT-PRINT"},
	}}
	return runAPI
}

func TestDevRunBanner_CountsByKind(t *testing.T) {
	out, err := bannerRun(t, serviceConfig, mixedResourcesAPI(), "", func(env *Env) { liveCredential(env, t, time.Now().Add(8*time.Hour)) })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "values       4 variables from Nexus (live) - 2 secrets, 1 config, 1 flag") {
		t.Errorf("the count is broken down by kind:\n%s", out)
	}
	if strings.Contains(out, "loaded") || strings.Contains(out, "STRIPE_KEY") {
		t.Errorf("names are listed only with --verbose:\n%s", out)
	}
}

func TestDevRunBanner_VerboseListsNamesByKindWithoutValues(t *testing.T) {
	out, err := bannerRun(t, serviceConfig, mixedResourcesAPI(), "", func(env *Env) {
		liveCredential(env, t, time.Now().Add(8*time.Hour))
		env.Verbose = true
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := "  loaded       secret  DB_PASSWORD\n" +
		"               secret  STRIPE_KEY\n" +
		"               config  APP_ENV\n" +
		"               flag    NEW_CHECKOUT\n"
	if !strings.Contains(out, want) {
		t.Errorf("want the list\n%s\nin:\n%s", want, out)
	}
	if strings.Contains(out, "DO-NOT-PRINT") || strings.Contains(out, "tok-") {
		t.Errorf("--verbose lists names, never values or tokens:\n%s", out)
	}
}

func TestDevRunBanner_NothingLoadedHasNoBreakdown(t *testing.T) {
	var b bytes.Buffer
	devRunBanner(&b, devRunBannerInfo{Script: "s", Command: "c", Verbose: true}, time.Now())
	if !strings.Contains(b.String(), "values       0 variables from Nexus (live)\n") || strings.Contains(b.String(), "loaded") {
		t.Errorf("got:\n%s", b.String())
	}
}

func TestDevRunCmd_VerboseFlag(t *testing.T) {
	f := devRunCmd.Flags().Lookup("verbose")
	if f == nil || f.Shorthand != "v" || f.DefValue != "false" {
		t.Fatalf("dev run takes --verbose / -v, off by default: %+v", f)
	}
}
