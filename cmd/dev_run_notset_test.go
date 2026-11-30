package cmd

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/api"
)

// --- secrets declared without a value ---

func runWithSecrets(t *testing.T, quiet bool, resources []api.Resource, apiErr error) (stderr string, ran bool) {
	t.Helper()
	dir := t.TempDir()
	writeRunConfig(t, dir, minimalConfig)
	writeRunWx(t, dir, ".wx", minimalWx)
	env := devRunEnv(t, dir)
	env.Quiet = quiet
	fakeAPI := &fakeRunAPI{resources: map[string][]api.Resource{"s-1": resources}, err: apiErr}

	err := RunDevRun(context.Background(), env, fakeAPI, "", "", func(_, _ []string, _ string) error { ran = true; return nil }, nil)
	require.NoError(t, err)
	return env.Err.(*bytes.Buffer).String(), ran
}

func TestRunDevRun_WarnsAboutSecretsWithoutAValue(t *testing.T) {
	resources := []api.Resource{
		{Kind: "secret", Key: "DB_PASSWORD", NotSet: true},
		{Kind: "secret", Key: "API_TOKEN", Value: "t0ken"},
	}
	const want = "⚠ secret DB_PASSWORD (payments) has no value yet - the application will not receive it; set it with 'westyx secret set DB_PASSWORD <value> --service=payments'"

	t.Run("names the secret and still runs", func(t *testing.T) {
		stderr, ran := runWithSecrets(t, false, resources, nil)
		assert.True(t, ran, "a warning never stops the run")
		assert.Contains(t, stderr, want)
		assert.NotContains(t, stderr, "secret API_TOKEN")
	})
	t.Run("survives --quiet", func(t *testing.T) {
		stderr, _ := runWithSecrets(t, true, resources, nil)
		assert.Contains(t, stderr, want)
	})
	t.Run("says nothing when every secret has a value", func(t *testing.T) {
		stderr, _ := runWithSecrets(t, false, resources[1:], nil)
		assert.NotContains(t, stderr, "has no value yet")
	})
	t.Run("an unreachable Nexus still runs, from the cache", func(t *testing.T) {
		stderr, ran := runWithSecrets(t, false, nil, errors.New("connection refused"))
		assert.True(t, ran)
		assert.NotContains(t, stderr, "has no value yet")
	})
}
