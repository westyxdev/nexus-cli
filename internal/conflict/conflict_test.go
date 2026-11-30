package conflict_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/westyxdev/nexus-cli/internal/conflict"
)

func TestEffectivePolicy(t *testing.T) {
	tests := []struct {
		name     string
		resource string
		defaults string
		want     conflict.Policy
	}{
		{"resource set, defaults set → resource wins", "overwrite", "ask", conflict.Overwrite},
		{"resource empty, defaults set → defaults", "", "overwrite", conflict.Overwrite},
		{"both empty → keep", "", "", conflict.Keep},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := conflict.EffectivePolicy(tt.resource, tt.defaults)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestResolve(t *testing.T) {
	tests := []struct {
		name   string
		policy conflict.Policy
		flags  conflict.Flags
		want   conflict.Action
	}{
		{"keep, no flags → skip", conflict.Keep, conflict.Flags{}, conflict.SkipKept},
		{"keep, --overwrite → update", conflict.Keep, conflict.Flags{Overwrite: true}, conflict.Update},
		{"keep, --ask → prompt", conflict.Keep, conflict.Flags{Ask: true}, conflict.Prompt},
		{"overwrite policy, no flags → update", conflict.Overwrite, conflict.Flags{}, conflict.Update},
		{"overwrite policy, --ask → update (policy beats --ask)", conflict.Overwrite, conflict.Flags{Ask: true}, conflict.Update},
		{"ask policy, no flags → skip with hint", conflict.Ask, conflict.Flags{}, conflict.SkipAskHint},
		{"ask policy, --overwrite → update", conflict.Ask, conflict.Flags{Overwrite: true}, conflict.Update},
		{"ask policy, --ask → prompt", conflict.Ask, conflict.Flags{Ask: true}, conflict.Prompt},
		{"overwrite policy, --overwrite → update", conflict.Overwrite, conflict.Flags{Overwrite: true}, conflict.Update},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := conflict.Resolve(tt.policy, tt.flags)
			assert.Equal(t, tt.want, got)
		})
	}
}
