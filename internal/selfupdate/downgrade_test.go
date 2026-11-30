package selfupdate_test

import (
	"testing"

	"github.com/westyxdev/nexus-cli/internal/selfupdate"
)

func TestClassifyUpgrade(t *testing.T) {
	tests := []struct {
		name    string
		running string
		target  string
		form    selfupdate.Form
		want    selfupdate.Decision
	}{
		// target > running → always proceed
		{"newer exact version proceeds", "0.5.0", "0.6.0", selfupdate.FormExact, selfupdate.DecisionProceed},
		{"newer channel proceeds", "0.5.0", "0.6.0", selfupdate.FormChannel, selfupdate.DecisionProceed},
		{"newer major-minor proceeds", "0.5.0", "0.6.0", selfupdate.FormMajorMinor, selfupdate.DecisionProceed},

		// target == running → already up to date
		{"exact same version", "0.6.0", "0.6.0", selfupdate.FormExact, selfupdate.DecisionAlreadyUpToDate},
		{"channel same version", "0.6.0", "0.6.0", selfupdate.FormChannel, selfupdate.DecisionAlreadyUpToDate},

		// exact downgrade, parseable running → prompt
		{"exact older with parseable running", "0.6.0", "0.5.0", selfupdate.FormExact, selfupdate.DecisionDowngradePrompt},
		{"exact older beta with parseable running", "0.7.0", "0.6.0-beta.1", selfupdate.FormExact, selfupdate.DecisionDowngradePrompt},

		// exact downgrade, dev/unparseable running → no prompt
		{"exact older with dev running version", "dev", "0.5.0", selfupdate.FormExact, selfupdate.DecisionProceed},
		{"exact older with unparseable running", "unknown", "0.5.0", selfupdate.FormExact, selfupdate.DecisionProceed},

		// channel-alone, latest < running → channel-edge
		{"channel latest older than running", "0.7.0", "0.6.0-dev.3", selfupdate.FormChannel, selfupdate.DecisionChannelEdge},
		{"channel latest same major older minor", "0.7.0", "0.6.0", selfupdate.FormChannel, selfupdate.DecisionChannelEdge},

		// major-minor with target < running → already up to date (no downgrade prompt)
		{"major-minor older than running", "0.7.0", "0.6.0", selfupdate.FormMajorMinor, selfupdate.DecisionAlreadyUpToDate},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := selfupdate.ClassifyUpgrade(tt.running, tt.target, tt.form)
			if got != tt.want {
				t.Errorf("ClassifyUpgrade(%q, %q, %v) = %v, want %v",
					tt.running, tt.target, tt.form, got, tt.want)
			}
		})
	}
}
