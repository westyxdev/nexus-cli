package cmd

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/devcreds"
)

func makeEntry(name, endpoint string, delta time.Duration) devcreds.Entry {
	return devcreds.Entry{
		ServiceID:    "svc-1",
		ServiceName:  name,
		Endpoint:     endpoint,
		Token:        "session-token",
		ExpiresAt:    time.Now().Add(delta),
		Environments: []string{"develop"},
	}
}

func TestCredStatus_ValidWhen31mRemaining(t *testing.T) {
	now := time.Now()
	e := now.Add(31 * time.Minute)
	assert.Equal(t, "✓ valid", credStatus(devcreds.Entry{Token: "t", ExpiresAt: e}, now))
}

func TestCredStatus_ExpiringWhen29mRemaining(t *testing.T) {
	now := time.Now()
	e := now.Add(29 * time.Minute)
	assert.Equal(t, "⚠ expiring", credStatus(devcreds.Entry{Token: "t", ExpiresAt: e}, now))
}

func TestCredStatus_ExpiredWhenPast(t *testing.T) {
	now := time.Now()
	e := now.Add(-time.Second)
	assert.Equal(t, "✗ expired", credStatus(devcreds.Entry{Token: "t", ExpiresAt: e}, now))
}

func TestFormatExpiry_LargeDuration(t *testing.T) {
	now := time.Now()
	e := now.Add(6*time.Hour + 42*time.Minute)
	assert.Contains(t, formatExpiry(e, now), "in 6h")
}

func TestFormatExpiry_SmallDuration(t *testing.T) {
	now := time.Now()
	e := now.Add(30 * time.Minute)
	s := formatExpiry(e, now)
	assert.Contains(t, s, "in 30m")
}

func TestFormatExpiry_Expired(t *testing.T) {
	now := time.Now()
	assert.Equal(t, "expired", formatExpiry(now.Add(-time.Second), now))
}

func TestRunDevStatus_JSONFormat(t *testing.T) {
	entries := []devcreds.Entry{
		makeEntry("my-api", "https://a.westyx.dev", 8*time.Hour),
	}
	var out bytes.Buffer
	err := RunDevStatus(entries, &out, "json")
	require.NoError(t, err)

	var rows []map[string]any
	require.NoError(t, json.Unmarshal(out.Bytes(), &rows))
	require.Len(t, rows, 1)
	assert.Equal(t, "my-api", rows[0]["service_name"])
	assert.Equal(t, "✓ valid", rows[0]["status"])
	// expires_at must be RFC3339
	expiresAt, ok := rows[0]["expires_at"].(string)
	require.True(t, ok)
	_, err = time.Parse(time.RFC3339, expiresAt)
	assert.NoError(t, err)
}

func TestRunDevStatus_PlainFormat(t *testing.T) {
	entries := []devcreds.Entry{
		makeEntry("my-api", "https://a.westyx.dev", 8*time.Hour),
	}
	var out bytes.Buffer
	err := RunDevStatus(entries, &out, "plain")
	require.NoError(t, err)

	line := strings.TrimSpace(out.String())
	parts := strings.Split(line, "\t")
	require.Len(t, parts, 3)
	assert.Equal(t, "my-api", parts[0])
	assert.Equal(t, "https://a.westyx.dev", parts[1])
	assert.Equal(t, "✓ valid", parts[2])
}

func TestRunDevStatus_EmptyState_JSONEmitsEmptyArray(t *testing.T) {
	var out bytes.Buffer
	err := RunDevStatus([]devcreds.Entry{}, &out, "json")
	require.NoError(t, err)
	assert.Contains(t, out.String(), "[]")
}

func TestRunDevStatus_EmptyState_PlainEmitsNothing(t *testing.T) {
	var out bytes.Buffer
	err := RunDevStatus([]devcreds.Entry{}, &out, "plain")
	require.NoError(t, err)
	assert.Empty(t, strings.TrimSpace(out.String()))
}

// The SDK skips an entry without a token, so status must not call it valid -
// which is exactly what hid a token-less credential written by dev setup.
func TestCredStatus_NoTokenIsNeverValid(t *testing.T) {
	now := time.Now()
	assert.Equal(t, "✗ no token", credStatus(devcreds.Entry{ExpiresAt: now.Add(8 * time.Hour)}, now))
}

// The token is a live bearer credential; status output ends up in terminals and
// CI logs, so it reports whether one is present, never the value.
func TestRunDevStatus_JSONNeverPrintsTheToken(t *testing.T) {
	var buf bytes.Buffer
	e := makeEntry("website", "https://neon-ocean.westyx.dev", 8*time.Hour)
	e.Token = "live-session-token-value"
	require.NoError(t, RunDevStatus([]devcreds.Entry{e}, &buf, "json"))
	assert.NotContains(t, buf.String(), "live-session-token-value")
	assert.Contains(t, buf.String(), `"has_token":true`)
}
