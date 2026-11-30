package selfupdate_test

import (
	"testing"

	"github.com/westyxdev/nexus-cli/internal/selfupdate"
)

func TestIsManaged(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		goos     string
		writable bool
		want     bool
	}{
		// macOS: Homebrew cask path → managed
		{"darwin caskroom", "/usr/local/Caskroom/westyx/0.6.0/westyx", "darwin", false, true},
		{"darwin caskroom nested", "/opt/homebrew/Caskroom/westyx/1.0.0/westyx", "darwin", false, true},
		// macOS: other paths → self-managed
		{"darwin usr local bin", "/usr/local/bin/westyx", "darwin", false, false},
		{"darwin home bin", "/home/user/bin/westyx", "darwin", false, false},

		// Linux: system paths not user-writable → managed
		{"linux usr bin unwritable", "/usr/bin/westyx", "linux", false, true},
		{"linux usr local bin unwritable", "/usr/local/bin/westyx", "linux", false, true},
		{"linux opt unwritable", "/opt/westyx/bin/westyx", "linux", false, true},
		// Linux: same paths but user-writable → self-managed
		{"linux usr bin writable", "/usr/bin/westyx", "linux", true, false},
		{"linux usr local bin writable", "/usr/local/bin/westyx", "linux", true, false},
		{"linux opt writable", "/opt/westyx/bin/westyx", "linux", true, false},
		// Linux: other paths → self-managed regardless of writability
		{"linux home bin", "/home/user/bin/westyx", "linux", false, false},
		{"linux home bin writable", "/home/user/.local/bin/westyx", "linux", true, false},

		// Windows: Program Files → managed
		{"windows program files", `C:\Program Files\westyx\westyx.exe`, "windows", false, true},
		{"windows program files x86", `C:\Program Files (x86)\westyx\westyx.exe`, "windows", false, true},
		// Windows: other paths → self-managed
		{"windows user bin", `C:\Users\botond\bin\westyx.exe`, "windows", false, false},
		{"windows user local", `C:\Users\botond\AppData\Local\westyx\westyx.exe`, "windows", false, false},

		// Unknown OS → self-managed
		{"unknown os", "/usr/bin/westyx", "freebsd", false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := selfupdate.IsManaged(tt.path, tt.goos, tt.writable)
			if got != tt.want {
				t.Errorf("IsManaged(%q, %q, %v) = %v, want %v", tt.path, tt.goos, tt.writable, got, tt.want)
			}
		})
	}
}
