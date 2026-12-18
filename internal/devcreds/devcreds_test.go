package devcreds_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/devcreds"
)

func entry(serviceID, name, endpoint string, expiresAt time.Time) devcreds.Entry {
	return devcreds.Entry{
		ServiceID:    serviceID,
		ServiceName:  name,
		TenantID:     "tenant-1",
		ProjectID:    "project-1",
		Endpoint:     endpoint,
		Token:        "tok",
		ExpiresAt:    expiresAt,
		Environments: []string{"develop"},
	}
}

func TestLoad_AbsentFileReturnsNil(t *testing.T) {
	dir := t.TempDir()
	got, err := devcreds.Load(dir)
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestSaveLoad_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	exp := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	entries := []devcreds.Entry{entry("svc-1", "my-api", "https://a.westyx.dev", exp)}

	require.NoError(t, devcreds.Save(dir, entries))

	got, err := devcreds.Load(dir)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "svc-1", got[0].ServiceID)
	assert.Equal(t, "my-api", got[0].ServiceName)
	assert.Equal(t, "https://a.westyx.dev", got[0].Endpoint)
	assert.True(t, got[0].ExpiresAt.Equal(exp))
}

func TestSave_FileMode0600(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, devcreds.Save(dir, nil))

	info, err := os.Stat(devcreds.Path(dir))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0600), info.Mode().Perm())
}

func TestSave_CreatesParentDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sub", "deep")
	require.NoError(t, devcreds.Save(dir, nil))
	_, err := os.Stat(devcreds.Path(dir))
	require.NoError(t, err)
}

func TestUpsert_Append(t *testing.T) {
	exp := time.Now().Add(time.Hour)
	e := entry("svc-1", "api", "https://a.westyx.dev", exp)
	result := devcreds.Upsert(nil, e)
	require.Len(t, result, 1)
	assert.Equal(t, "svc-1", result[0].ServiceID)
}

func TestUpsert_Overwrite(t *testing.T) {
	exp := time.Now().Add(time.Hour)
	existing := []devcreds.Entry{entry("svc-1", "api", "https://a.westyx.dev", exp)}
	newer := entry("svc-1", "api", "https://a.westyx.dev", exp.Add(time.Hour))
	newer.Token = "newtoken"

	result := devcreds.Upsert(existing, newer)
	require.Len(t, result, 1)
	assert.Equal(t, "newtoken", result[0].Token)
}

func TestUpsert_AppendWhenDifferentEndpoint(t *testing.T) {
	exp := time.Now().Add(time.Hour)
	existing := []devcreds.Entry{entry("svc-1", "api", "https://a.westyx.dev", exp)}
	other := entry("svc-1", "api", "https://b.westyx.dev", exp)

	result := devcreds.Upsert(existing, other)
	assert.Len(t, result, 2)
}

func TestRemoveByService_MatchesID(t *testing.T) {
	exp := time.Now().Add(time.Hour)
	entries := []devcreds.Entry{
		entry("svc-1", "api", "https://a.westyx.dev", exp),
		entry("svc-2", "payments", "https://b.westyx.dev", exp),
	}
	result := devcreds.RemoveByService(entries, "svc-1")
	require.Len(t, result, 1)
	assert.Equal(t, "svc-2", result[0].ServiceID)
}

func TestRemoveByService_MatchesName(t *testing.T) {
	exp := time.Now().Add(time.Hour)
	entries := []devcreds.Entry{
		entry("svc-1", "api", "https://a.westyx.dev", exp),
		entry("svc-2", "payments", "https://b.westyx.dev", exp),
	}
	result := devcreds.RemoveByService(entries, "payments")
	require.Len(t, result, 1)
	assert.Equal(t, "svc-1", result[0].ServiceID)
}

func TestRemoveAll_LeavesEmptyList(t *testing.T) {
	exp := time.Now().Add(time.Hour)
	entries := []devcreds.Entry{entry("svc-1", "api", "https://a.westyx.dev", exp)}
	result := devcreds.RemoveAll(entries)
	assert.Empty(t, result)
}

func TestSave_EmptyListRoundTrip(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, devcreds.Save(dir, []devcreds.Entry{}))
	got, err := devcreds.Load(dir)
	require.NoError(t, err)
	assert.NotNil(t, got)
	assert.Empty(t, got)
}

// The on-disk key names are a cross-repo contract: every Nexus SDK parses this
// file to find a developer credential, so a rename breaks all of them at once.
// The round-trip tests above cannot catch that, because they rename both sides.
func TestSave_OnDiskKeysAreTheCrossRepoContract(t *testing.T) {
	dir := t.TempDir()
	exp := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	require.NoError(t, devcreds.Save(dir, []devcreds.Entry{
		entry("svc-1", "my-api", "https://a.westyx.dev", exp),
	}))

	raw, err := os.ReadFile(devcreds.Path(dir))
	require.NoError(t, err)

	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc), "the file must be valid JSON")
	assert.EqualValues(t, 1, doc["version"])

	creds, ok := doc["credentials"].([]any)
	require.True(t, ok, "credentials must be a list")
	require.Len(t, creds, 1)
	got, ok := creds[0].(map[string]any)
	require.True(t, ok)

	for _, key := range []string{
		"service_id", "service_name", "tenant_id", "project_id",
		"endpoint", "token", "expires_at", "environments",
	} {
		assert.Contains(t, got, key, "SDKs read this key by name")
	}
}

// expires_at must be a quoted RFC 3339 string. Under the previous YAML encoding
// it was unquoted, and three parsers disagreed on the resulting type - one saw a
// string, one a datetime, one an integer.
func TestSave_ExpiresAtIsAQuotedRFC3339String(t *testing.T) {
	dir := t.TempDir()
	exp := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	require.NoError(t, devcreds.Save(dir, []devcreds.Entry{
		entry("svc-1", "my-api", "https://a.westyx.dev", exp),
	}))

	raw, err := os.ReadFile(devcreds.Path(dir))
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"expires_at": "2026-06-01T10:00:00Z"`)
}

func TestLoad_LegacyYAMLOnlyReportsMigration(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(devcreds.LegacyPath(dir), []byte("version: 1\n"), 0600))

	_, err := devcreds.Load(dir)
	require.ErrorIs(t, err, devcreds.ErrLegacyFormat)
	assert.Contains(t, err.Error(), "westyx dev setup", "the error must name the fix")
}

func TestSave_RemovesTheLegacyFile(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(devcreds.LegacyPath(dir), []byte("version: 1\n"), 0600))

	require.NoError(t, devcreds.Save(dir, []devcreds.Entry{}))

	_, err := os.Stat(devcreds.LegacyPath(dir))
	assert.True(t, os.IsNotExist(err), "a stale YAML file must not survive a save")

	got, err := devcreds.Load(dir)
	require.NoError(t, err, "Load must not report the legacy format once JSON exists")
	assert.Empty(t, got)
}

func TestEntry_Reaches(t *testing.T) {
	session := devcreds.Entry{Environments: []string{"develop", "dev-me"}}
	tests := []struct {
		name  string
		entry devcreds.Entry
		env   string
		want  bool
	}{
		{"listed environment", session, "develop", true},
		{"environment outside the list", session, "prod", false},
		{"unknown environment", session, "", true},
		{"credential without a list", devcreds.Entry{}, "prod", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.entry.Reaches(tt.env); got != tt.want {
				t.Errorf("Reaches(%q) = %v, want %v", tt.env, got, tt.want)
			}
		})
	}
}

func TestProfileIsolation_UpsertFilterAndRemove(t *testing.T) {
	exp := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	eDefaultLegacy := entry("svc-1", "api-default", "https://api-a.westyx.dev", exp) // Profile == "" -> "default"
	eWork := entry("svc-2", "api-work", "https://api-b.westyx.dev", exp)
	eWork.Profile = "work"
	eWork.Token = "work-tok"

	var entries []devcreds.Entry
	entries = devcreds.Upsert(entries, eDefaultLegacy)
	entries = devcreds.Upsert(entries, eWork)
	require.Len(t, entries, 2, "distinct services across profiles stay isolated")

	// Same (service_id, endpoint) overwrites in place so SDKs never see duplicate endpoints.
	eSameEndpoint := entry("svc-1", "api-default", "https://api-a.westyx.dev", exp)
	eSameEndpoint.Profile = "work"
	eSameEndpoint.Token = "work-override-tok"
	entries = devcreds.Upsert(entries, eSameEndpoint)
	require.Len(t, entries, 2, "same (service_id, endpoint) must replace in place for SDK compatibility")
	assert.Equal(t, "work-override-tok", entries[0].Token)
	assert.Equal(t, "work", entries[0].Profile)

	// Restore distinct default + work entries for filter/remove assertions.
	eDefaultLegacy.Profile = "default"
	eDefaultLegacy.Token = "def-tok"
	entries = devcreds.Upsert(entries, eDefaultLegacy)

	defOnly := devcreds.FilterByProfile(entries, "default")
	require.Len(t, defOnly, 1)
	assert.Equal(t, "def-tok", defOnly[0].Token)

	workOnly := devcreds.FilterByProfile(entries, "work")
	require.Len(t, workOnly, 1)
	assert.Equal(t, "work-tok", workOnly[0].Token)

	afterServiceRemove := devcreds.RemoveByServiceInProfile(entries, "api-work", "work")
	require.Len(t, afterServiceRemove, 1)
	assert.Equal(t, "def-tok", afterServiceRemove[0].Token)

	entries = devcreds.Upsert(entries, eWork)
	afterProfileRemove := devcreds.RemoveByProfile(entries, "default")
	require.Len(t, afterProfileRemove, 1)
	assert.Equal(t, "work-tok", afterProfileRemove[0].Token)
}
