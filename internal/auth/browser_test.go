package auth

import "testing"

func TestValidateBrowserURL(t *testing.T) {
	cases := []struct {
		name    string
		url     string
		wantErr bool
	}{
		{"https ok", "https://auth.westyx.dev/authorize?x=1", false},
		{"http loopback ok", "http://127.0.0.1:54321/callback", false},
		{"empty rejected", "", true},
		{"leading dash rejected", "-malicious", true},
		{"dash flaglike rejected", "--version", true},
		{"file scheme rejected", "file:///etc/passwd", true},
		{"javascript scheme rejected", "javascript:alert(1)", true},
		{"scheme-less rejected", "auth.westyx.dev/authorize", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateBrowserURL(tc.url)
			if tc.wantErr && err == nil {
				t.Fatalf("validateBrowserURL(%q) = nil, want error", tc.url)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("validateBrowserURL(%q) = %v, want nil", tc.url, err)
			}
		})
	}
}
