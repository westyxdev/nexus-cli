package auth

import (
	"fmt"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
)

// validateBrowserURL rejects anything that is not a plain http(s) URL before it
// is handed to the platform browser opener. This blocks argument injection (a
// value starting with "-" could be parsed as a flag by open/xdg-open) and any
// non-web scheme (file://, javascript:, etc.). The auth flow only ever opens
// an https authorization URL it builds itself; this is defense in depth.
func validateBrowserURL(rawURL string) error {
	if rawURL == "" || strings.HasPrefix(rawURL, "-") {
		return fmt.Errorf("refusing to open unsafe URL %q", rawURL)
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid URL %q: %w", rawURL, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("refusing to open non-http(s) URL %q", rawURL)
	}
	return nil
}

func defaultBrowserOpener(rawURL string) error {
	if err := validateBrowserURL(rawURL); err != nil {
		return err
	}
	var cmd string
	var args []string
	switch runtime.GOOS {
	case "darwin":
		cmd = "open"
		args = []string{rawURL}
	case "windows":
		cmd = "rundll32"
		args = []string{"url.dll,FileProtocolHandler", rawURL}
	default:
		cmd = "xdg-open"
		args = []string{rawURL}
	}
	return exec.Command(cmd, args...).Start()
}
