package analyze_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/analyze"
	"github.com/westyxdev/nexus-cli/internal/dotenv"
)

// --- Classify ---

func TestClassify_BooleanValue_Flag(t *testing.T) {
	assert.Equal(t, analyze.TypeFlag, analyze.Classify("FEATURE_X", "true"))
	assert.Equal(t, analyze.TypeFlag, analyze.Classify("FEATURE_X", "false"))
	assert.Equal(t, analyze.TypeFlag, analyze.Classify("FEATURE_X", "TRUE"))
	assert.Equal(t, analyze.TypeFlag, analyze.Classify("FEATURE_X", "False"))
}

func TestClassify_SecretKeyword_Secret(t *testing.T) {
	assert.Equal(t, analyze.TypeSecret, analyze.Classify("DB_PASSWORD", "abc123"))
	assert.Equal(t, analyze.TypeSecret, analyze.Classify("API_TOKEN", "tok"))
	assert.Equal(t, analyze.TypeSecret, analyze.Classify("AWS_SECRET", "abc"))
	assert.Equal(t, analyze.TypeSecret, analyze.Classify("SIGNING_KEY", "abc"))
	assert.Equal(t, analyze.TypeSecret, analyze.Classify("PW", "somepass"))
	assert.Equal(t, analyze.TypeSecret, analyze.Classify("AUTH", "bearer"))
}

func TestClassify_SecretKeywordWordBoundary(t *testing.T) {
	// AUTH matches but AUTHOR does not
	assert.Equal(t, analyze.TypeSecret, analyze.Classify("AUTH", "val"))
	assert.Equal(t, analyze.TypeConfig, analyze.Classify("AUTHOR", "val"))
	// PW matches but WORKFLOW does not
	assert.Equal(t, analyze.TypeSecret, analyze.Classify("PW", "val"))
	assert.Equal(t, analyze.TypeConfig, analyze.Classify("WORKFLOW", "val"))
}

func TestClassify_CredentialURL_Secret(t *testing.T) {
	assert.Equal(t, analyze.TypeSecret, analyze.Classify("DB_URL", "postgres://user:pass@host/db"))
	assert.Equal(t, analyze.TypeSecret, analyze.Classify("REDIS_URL", "redis://admin:s3cr3t@redis:6379"))
}

func TestClassify_CredentialQueryString_Secret(t *testing.T) {
	assert.Equal(t, analyze.TypeSecret, analyze.Classify("CONN", "host=db;password=abc123"))
	assert.Equal(t, analyze.TypeSecret, analyze.Classify("CONN", "host=db;passwd=abc"))
	assert.Equal(t, analyze.TypeSecret, analyze.Classify("CONN", "host=db;secret=abc"))
}

func TestClassify_Default_Config(t *testing.T) {
	assert.Equal(t, analyze.TypeConfig, analyze.Classify("LOG_LEVEL", "debug"))
	assert.Equal(t, analyze.TypeConfig, analyze.Classify("MAX_RETRIES", "5"))
	assert.Equal(t, analyze.TypeConfig, analyze.Classify("DB_HOST", "localhost"))
}

// --- GroupByPrefix ---

func TestGroupByPrefix_SingletonUnclassified(t *testing.T) {
	entries := []dotenv.Entry{{Key: "PAYMENTS_KEY", Value: "v"}}
	groups, singles := analyze.GroupByPrefix(entries)
	assert.Empty(t, groups)
	require.Len(t, singles, 1)
	assert.Equal(t, "PAYMENTS_KEY", singles[0].Key)
}

func TestGroupByPrefix_TwoEntriesSamePrefixFormsGroup(t *testing.T) {
	entries := []dotenv.Entry{
		{Key: "PAYMENTS_KEY", Value: "v1"},
		{Key: "PAYMENTS_SECRET", Value: "v2"},
	}
	groups, singles := analyze.GroupByPrefix(entries)
	assert.Empty(t, singles)
	require.Len(t, groups, 1)
	assert.Equal(t, "payments", groups[0].Name)
	require.Len(t, groups[0].Entries, 2)
}

func TestGroupByPrefix_CaseInsensitivePrefix(t *testing.T) {
	entries := []dotenv.Entry{
		{Key: "PAYMENTS_X", Value: "a"},
		{Key: "payments_y", Value: "b"},
	}
	groups, singles := analyze.GroupByPrefix(entries)
	assert.Empty(t, singles)
	require.Len(t, groups, 1)
	assert.Equal(t, "payments", groups[0].Name)
}

func TestGroupByPrefix_MultipleGroups(t *testing.T) {
	entries := []dotenv.Entry{
		{Key: "DB_HOST", Value: "localhost"},
		{Key: "DB_PORT", Value: "5432"},
		{Key: "REDIS_HOST", Value: "localhost"},
		{Key: "REDIS_PORT", Value: "6379"},
	}
	groups, singles := analyze.GroupByPrefix(entries)
	assert.Empty(t, singles)
	assert.Len(t, groups, 2)
}

func TestGroupByPrefix_NoUnderscore_Singleton(t *testing.T) {
	entries := []dotenv.Entry{{Key: "HOSTNAME", Value: "host"}}
	groups, singles := analyze.GroupByPrefix(entries)
	assert.Empty(t, groups)
	assert.Len(t, singles, 1)
}

// Measured on a real .env (2026-09-29): WESTYX_API_KEY=wxs_... came out as a
// plain config, because api_key was compared one segment at a time.
func TestClassify_SecretsTheOldRuleMissed(t *testing.T) {
	cases := map[string]string{
		"WESTYX_API_KEY":     "wxs_9324e2b51de6e1a6",
		"SOME_API_KEY":       "abc123",
		"STRIPE_PRIVATE_KEY": "pk-material",
		"api-key":            "abc123",
		"UPSTREAM":           "wxs_innocuous_name_live_key", // the value alone is enough
		"PAYMENTS_BACKEND":   "sk_live_51Hxyz",
		"CI_BOT":             "ghp_abcdefghijklmnop",
		"NOTIFIER":           "xoxb-1234-5678",
	}
	for key, value := range cases {
		if got := analyze.Classify(key, value); got != analyze.TypeSecret {
			t.Errorf("analyze.Classify(%q, %q) = %v, want secret", key, value, got)
		}
	}
}

// A keyword must still match whole segments: "key" alone is not a keyword, and
// "api" inside a longer word is not "api_key".
func TestClassify_NoFalsePositivesFromTheNewRules(t *testing.T) {
	cases := map[string]string{
		"MONKEY_API":   "https://example.com",
		"KEY_NAME":     "primary",
		"CAPI_KEYRING": "local",
		"APP_ENV":      "development",
	}
	for key, value := range cases {
		if got := analyze.Classify(key, value); got != analyze.TypeConfig {
			t.Errorf("analyze.Classify(%q, %q) = %v, want config", key, value, got)
		}
	}
}
