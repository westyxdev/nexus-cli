package cmd

import (
	"bytes"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/westyxdev/nexus-cli/internal/devcreds"
)

func TestRunDevStatus_NoEntries_PrintsEmptyState(t *testing.T) {
	var out bytes.Buffer
	err := RunDevStatus(nil, &out, "table")
	assert.NoError(t, err)
	assert.Contains(t, out.String(), "No Developer WIF credentials configured")
}

func TestRunDevStatus_WithEntries_PrintsTable(t *testing.T) {
	entries := []devcreds.Entry{
		{
			ServiceName: "my-api",
			Endpoint:    "https://swift-ocean-a5rx7.westyx.dev",
			ExpiresAt:   time.Now().Add(2 * time.Hour),
		},
	}
	var out bytes.Buffer
	err := RunDevStatus(entries, &out, "table")
	assert.NoError(t, err)
	assert.Contains(t, out.String(), "my-api")
	assert.Contains(t, out.String(), "https://swift-ocean-a5rx7.westyx.dev")
	assert.Contains(t, out.String(), "SERVICE")
	assert.Contains(t, out.String(), "ENDPOINT")
	assert.Contains(t, out.String(), "EXPIRES")
	assert.Contains(t, out.String(), "STATUS")
}

func TestRunDevStatusWithOptions_ShowAllIncludesProfileColumn(t *testing.T) {
	entries := []devcreds.Entry{
		{
			ServiceName: "my-api",
			Endpoint:    "https://a.westyx.dev",
			Token:       "tok",
			ExpiresAt:   time.Now().Add(2 * time.Hour),
			Profile:     "work",
		},
	}
	var out bytes.Buffer
	err := RunDevStatusWithOptions(entries, &out, "table", true)
	assert.NoError(t, err)
	assert.Contains(t, out.String(), "PROFILE")
	assert.Contains(t, out.String(), "work")
}
