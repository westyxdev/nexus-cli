package cmd_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/westyxdev/nexus-cli/cmd"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/selfupdate"
)

func serveManifest(t *testing.T, version string) *httptest.Server {
	t.Helper()
	m := selfupdate.Manifest{
		ManifestVersion: 1,
		Channel:         "stable",
		Version:         version,
	}
	body, _ := json.Marshal(m)
	sum := sha256.Sum256(body)
	sumHex := hex.EncodeToString(sum[:])

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			w.Write(body) //nolint:errcheck
		case "/manifest.json.sha256":
			w.Write([]byte(sumHex)) //nolint:errcheck
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestRunUpgradeCheck_UpdateAvailable(t *testing.T) {
	srv := serveManifest(t, "0.6.0")
	defer srv.Close()

	var out bytes.Buffer
	err := cmd.RunUpgradeCheck(context.Background(), &out, srv.Client(), srv.URL, "0.5.0", "", "stable")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "0.6.0") {
		t.Errorf("output missing latest version: %q", got)
	}
	if !strings.Contains(got, "0.5.0") {
		t.Errorf("output missing running version: %q", got)
	}
	if !strings.Contains(strings.ToLower(got), "available") {
		t.Errorf("output missing update-available indicator: %q", got)
	}
}

func TestRunUpgradeCheck_MajorMinorNoMatch(t *testing.T) {
	// Server returns v1.3.0 but caller requests v1.2
	srv := serveManifest(t, "1.3.0")
	defer srv.Close()

	var out bytes.Buffer
	err := cmd.RunUpgradeCheck(context.Background(), &out, srv.Client(), srv.URL, "1.0.0", "v1.2", "stable")
	if err == nil {
		t.Fatal("expected error when major.minor has no match, got nil")
	}
	if !strings.Contains(err.Error(), "1.2") {
		t.Errorf("error should mention requested version, got: %v", err)
	}
}

func TestRunUpgradeCheck_UpToDate(t *testing.T) {
	srv := serveManifest(t, "0.6.0")
	defer srv.Close()

	var out bytes.Buffer
	err := cmd.RunUpgradeCheck(context.Background(), &out, srv.Client(), srv.URL, "0.6.0", "", "stable")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "0.6.0") {
		t.Errorf("output missing version: %q", got)
	}
	if strings.Contains(strings.ToLower(got), "available") {
		t.Errorf("output should not say 'available' when up to date: %q", got)
	}
}

// upgradeServer serves a complete upgrade scenario: manifest + archive + sha256.
func upgradeServer(t *testing.T, version string, archiveData []byte) *httptest.Server {
	t.Helper()

	archiveSum := sha256.Sum256(archiveData)
	archiveSumHex := hex.EncodeToString(archiveSum[:])

	m := selfupdate.Manifest{
		ManifestVersion: 1,
		Channel:         "stable",
		Version:         version,
		Platforms: []selfupdate.Platform{
			{
				OS:             runtime.GOOS,
				Arch:           runtime.GOARCH,
				DownloadURL:    "", // filled in by the handler dynamically
				ChecksumSHA256: archiveSumHex,
			},
		},
	}

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			m.Platforms[0].DownloadURL = srv.URL + "/archive.tar.gz"
			body, _ := json.Marshal(m)
			w.Write(body) //nolint:errcheck
		case "/manifest.json.sha256":
			m.Platforms[0].DownloadURL = srv.URL + "/archive.tar.gz"
			body, _ := json.Marshal(m)
			sum := sha256.Sum256(body)
			w.Write([]byte(hex.EncodeToString(sum[:]))) //nolint:errcheck
		case "/archive.tar.gz":
			w.Write(archiveData) //nolint:errcheck
		default:
			http.NotFound(w, r)
		}
	}))
	return srv
}

// fakeBinary builds a minimal tar.gz archive containing a "westyx" entry.
func fakeBinary(t *testing.T, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "westyx", Mode: 0755, Size: int64(len(content))})
	tw.Write(content) //nolint:errcheck
	tw.Close()        //nolint:errcheck
	gz.Close()        //nolint:errcheck
	return buf.Bytes()
}

// serveVersionedManifest serves a manifest at /<semver>/manifest.json (for --version vX.Y.Z).
func serveVersionedManifest(t *testing.T, semver string) *httptest.Server {
	t.Helper()
	m := selfupdate.Manifest{
		ManifestVersion: 1,
		Channel:         "stable",
		Version:         semver,
	}
	body, _ := json.Marshal(m)
	sum := sha256.Sum256(body)
	sumHex := hex.EncodeToString(sum[:])
	path := "/" + semver + "/manifest.json"
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case path:
			w.Write(body) //nolint:errcheck
		case path + ".sha256":
			w.Write([]byte(sumHex)) //nolint:errcheck
		default:
			http.NotFound(w, r)
		}
	}))
}

// serveChannelManifest serves a manifest at /channels/<channel>/manifest.json.
func serveChannelManifest(t *testing.T, channel, version string) *httptest.Server {
	t.Helper()
	m := selfupdate.Manifest{
		ManifestVersion: 1,
		Channel:         channel,
		Version:         version,
	}
	body, _ := json.Marshal(m)
	sum := sha256.Sum256(body)
	sumHex := hex.EncodeToString(sum[:])
	path := "/channels/" + channel + "/manifest.json"
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case path:
			w.Write(body) //nolint:errcheck
		case path + ".sha256":
			w.Write([]byte(sumHex)) //nolint:errcheck
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestRunUpgrade_ManagedRefusal(t *testing.T) {
	srv := serveManifest(t, "0.6.0")
	defer srv.Close()

	var out bytes.Buffer
	err := cmd.RunUpgrade(context.Background(), &out, strings.NewReader(""), io.Discard, srv.Client(), cmd.UpgradeParams{
		Origin:         srv.URL,
		RunningVersion: "0.5.0",
		ExecPath:       t.TempDir() + "/westyx",
		Version:        "",
		Channel:        "stable",
		Managed:        true,
		Force:          false,
		Interactive:    false,
	})
	if err == nil {
		t.Fatal("expected error for managed install refusal, got nil")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "package manager") {
		t.Errorf("error should mention package manager, got: %v", err)
	}
}

func TestRunUpgrade_ManagedWithForce(t *testing.T) {
	newBinaryContent := []byte("new westyx binary v2")
	archive := fakeBinary(t, newBinaryContent)
	srv := upgradeServer(t, "0.7.0", archive)
	defer srv.Close()

	// Create a writable target file.
	target, err := os.CreateTemp(t.TempDir(), "westyx")
	if err != nil {
		t.Fatal(err)
	}
	target.WriteString("old binary") //nolint:errcheck
	target.Close()                   //nolint:errcheck

	var out bytes.Buffer
	err = cmd.RunUpgrade(context.Background(), &out, strings.NewReader(""), io.Discard, srv.Client(), cmd.UpgradeParams{
		Origin:         srv.URL,
		RunningVersion: "0.6.0",
		ExecPath:       target.Name(),
		Version:        "",
		Channel:        "stable",
		Managed:        true,
		Force:          true,
		Interactive:    false,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out.String(), "upgraded") {
		t.Errorf("output missing 'upgraded': %q", out.String())
	}
}

func TestRunUpgrade_HappyPath(t *testing.T) {
	newBinaryContent := []byte("new westyx binary content")
	archive := fakeBinary(t, newBinaryContent)
	srv := upgradeServer(t, "0.7.0", archive)
	defer srv.Close()

	target, err := os.CreateTemp(t.TempDir(), "westyx")
	if err != nil {
		t.Fatal(err)
	}
	target.WriteString("old binary") //nolint:errcheck
	target.Close()                   //nolint:errcheck

	var out bytes.Buffer
	err = cmd.RunUpgrade(context.Background(), &out, strings.NewReader(""), io.Discard, srv.Client(), cmd.UpgradeParams{
		Origin:         srv.URL,
		RunningVersion: "0.6.0",
		ExecPath:       target.Name(),
		Version:        "",
		Channel:        "stable",
		Managed:        false,
		Force:          false,
		Interactive:    false,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got := out.String()
	if !strings.Contains(got, "upgraded") {
		t.Errorf("output missing 'upgraded': %q", got)
	}
	if !strings.Contains(got, "0.6.0") {
		t.Errorf("output missing old version: %q", got)
	}
	if !strings.Contains(got, "0.7.0") {
		t.Errorf("output missing new version: %q", got)
	}

	replaced, _ := os.ReadFile(target.Name())
	if !bytes.Equal(replaced, newBinaryContent) {
		t.Errorf("binary was not replaced: got %q", replaced)
	}
}

func TestRunUpgrade_AlreadyUpToDate(t *testing.T) {
	srv := serveManifest(t, "0.6.0")
	defer srv.Close()

	var out bytes.Buffer
	err := cmd.RunUpgrade(context.Background(), &out, strings.NewReader(""), io.Discard, srv.Client(), cmd.UpgradeParams{
		Origin:         srv.URL,
		RunningVersion: "0.6.0",
		ExecPath:       t.TempDir() + "/westyx",
		Version:        "",
		Channel:        "stable",
		Managed:        false,
		Force:          false,
		Interactive:    false,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(strings.ToLower(out.String()), "up to date") {
		t.Errorf("expected 'up to date' message, got: %q", out.String())
	}
}

// --- S4 tests ---

func TestRunUpgrade_VersionNotFound(t *testing.T) {
	// Server returns 404 for the exact-version manifest path.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	var out bytes.Buffer
	err := cmd.RunUpgrade(context.Background(), &out, strings.NewReader(""), io.Discard, srv.Client(), cmd.UpgradeParams{
		Origin:         srv.URL,
		RunningVersion: "0.7.0",
		ExecPath:       t.TempDir() + "/westyx",
		Version:        "v0.5.0",
		Channel:        "stable",
		Managed:        false,
		Force:          false,
		Interactive:    false,
	})
	if err == nil {
		t.Fatal("expected error for version not found, got nil")
	}
	var cliErr *clierror.CLIError
	if !errors.As(err, &cliErr) || cliErr.Code != 1 {
		t.Errorf("expected exit code 1 CLIError, got: %v", err)
	}
	if !strings.Contains(err.Error(), "0.5.0") {
		t.Errorf("error should mention version, got: %v", err)
	}
	if !strings.Contains(strings.ToLower(err.Error()), "not found") {
		t.Errorf("error should say 'not found', got: %v", err)
	}
}

func TestRunUpgrade_DowngradePrompt_UserSaysNo(t *testing.T) {
	srv := serveVersionedManifest(t, "0.5.0")
	defer srv.Close()

	var out bytes.Buffer
	// running=0.7.0 > target=0.5.0, exact form, interactive, user says N
	err := cmd.RunUpgrade(context.Background(), &out, strings.NewReader("N\n"), io.Discard, srv.Client(), cmd.UpgradeParams{
		Origin:         srv.URL,
		RunningVersion: "0.7.0",
		ExecPath:       t.TempDir() + "/westyx",
		Version:        "v0.5.0",
		Channel:        "stable",
		Managed:        false,
		Force:          false,
		Interactive:    true,
	})
	if err != nil {
		t.Fatalf("expected nil (cancelled), got: %v", err)
	}
	got := strings.ToLower(out.String())
	if !strings.Contains(got, "cancel") && !strings.Contains(got, "abort") && !strings.Contains(got, "not install") {
		t.Errorf("output should indicate cancellation, got: %q", out.String())
	}
}

func TestRunUpgrade_DowngradePrompt_UserSaysYes(t *testing.T) {
	newBinaryContent := []byte("downgraded binary")
	archive := fakeBinary(t, newBinaryContent)

	// Build a server that serves the versioned manifest AND the archive.
	m := selfupdate.Manifest{
		ManifestVersion: 1,
		Channel:         "stable",
		Version:         "0.5.0",
		Platforms: []selfupdate.Platform{
			{OS: runtime.GOOS, Arch: runtime.GOARCH, ChecksumSHA256: ""},
		},
	}
	archiveSum := sha256.Sum256(archive)
	archiveSumHex := hex.EncodeToString(archiveSum[:])
	m.Platforms[0].ChecksumSHA256 = archiveSumHex

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.Platforms[0].DownloadURL = srv.URL + "/archive.tar.gz"
		body, _ := json.Marshal(m)
		sum := sha256.Sum256(body)
		switch r.URL.Path {
		case "/0.5.0/manifest.json":
			w.Write(body) //nolint:errcheck
		case "/0.5.0/manifest.json.sha256":
			w.Write([]byte(hex.EncodeToString(sum[:]))) //nolint:errcheck
		case "/archive.tar.gz":
			w.Write(archive) //nolint:errcheck
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	target, err := os.CreateTemp(t.TempDir(), "westyx")
	if err != nil {
		t.Fatal(err)
	}
	target.WriteString("current binary") //nolint:errcheck
	target.Close()                       //nolint:errcheck

	var out bytes.Buffer
	// running=0.7.0 > target=0.5.0, exact form, interactive, user says y
	err = cmd.RunUpgrade(context.Background(), &out, strings.NewReader("y\n"), io.Discard, srv.Client(), cmd.UpgradeParams{
		Origin:         srv.URL,
		RunningVersion: "0.7.0",
		ExecPath:       target.Name(),
		Version:        "v0.5.0",
		Channel:        "stable",
		Managed:        false,
		Force:          false,
		Interactive:    true,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out.String(), "0.5.0") {
		t.Errorf("output should mention target version, got: %q", out.String())
	}
	replaced, _ := os.ReadFile(target.Name())
	if !bytes.Equal(replaced, newBinaryContent) {
		t.Errorf("binary was not replaced after user confirmed: got %q", replaced)
	}
}

func TestRunUpgrade_DowngradeWithForce(t *testing.T) {
	newBinaryContent := []byte("downgraded binary forced")
	archive := fakeBinary(t, newBinaryContent)

	m := selfupdate.Manifest{
		ManifestVersion: 1,
		Channel:         "stable",
		Version:         "0.5.0",
		Platforms: []selfupdate.Platform{
			{OS: runtime.GOOS, Arch: runtime.GOARCH},
		},
	}
	archiveSum := sha256.Sum256(archive)
	m.Platforms[0].ChecksumSHA256 = hex.EncodeToString(archiveSum[:])

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.Platforms[0].DownloadURL = srv.URL + "/archive.tar.gz"
		body, _ := json.Marshal(m)
		sum := sha256.Sum256(body)
		switch r.URL.Path {
		case "/0.5.0/manifest.json":
			w.Write(body) //nolint:errcheck
		case "/0.5.0/manifest.json.sha256":
			w.Write([]byte(hex.EncodeToString(sum[:]))) //nolint:errcheck
		case "/archive.tar.gz":
			w.Write(archive) //nolint:errcheck
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	target, err := os.CreateTemp(t.TempDir(), "westyx")
	if err != nil {
		t.Fatal(err)
	}
	target.WriteString("current binary") //nolint:errcheck
	target.Close()                       //nolint:errcheck

	var out bytes.Buffer
	// --force skips the downgrade prompt entirely
	err = cmd.RunUpgrade(context.Background(), &out, strings.NewReader(""), io.Discard, srv.Client(), cmd.UpgradeParams{
		Origin:         srv.URL,
		RunningVersion: "0.7.0",
		ExecPath:       target.Name(),
		Version:        "v0.5.0",
		Channel:        "stable",
		Managed:        false,
		Force:          true,
		Interactive:    false,
	})
	if err != nil {
		t.Fatalf("unexpected error with --force: %v", err)
	}
	replaced, _ := os.ReadFile(target.Name())
	if !bytes.Equal(replaced, newBinaryContent) {
		t.Errorf("binary was not replaced with --force: got %q", replaced)
	}
}

func TestRunUpgrade_DowngradeNonInteractiveNoForce(t *testing.T) {
	srv := serveVersionedManifest(t, "0.5.0")
	defer srv.Close()

	var out bytes.Buffer
	// running=0.7.0 > target=0.5.0, non-interactive, no --force → exit 2
	err := cmd.RunUpgrade(context.Background(), &out, strings.NewReader(""), io.Discard, srv.Client(), cmd.UpgradeParams{
		Origin:         srv.URL,
		RunningVersion: "0.7.0",
		ExecPath:       t.TempDir() + "/westyx",
		Version:        "v0.5.0",
		Channel:        "stable",
		Managed:        false,
		Force:          false,
		Interactive:    false,
	})
	if err == nil {
		t.Fatal("expected exit 2 for non-interactive downgrade without --force, got nil")
	}
	var cliErr *clierror.CLIError
	if !errors.As(err, &cliErr) || cliErr.Code != 2 {
		t.Errorf("expected exit code 2 CLIError, got: %v", err)
	}
}

func TestRunUpgrade_ChannelEdge(t *testing.T) {
	// Channel dev latest is older than running version.
	srv := serveChannelManifest(t, "dev", "0.6.0-dev.3")
	defer srv.Close()

	var out bytes.Buffer
	// running=0.7.0, channel=dev, latest=0.6.0-dev.3 → channel-edge message
	err := cmd.RunUpgrade(context.Background(), &out, strings.NewReader(""), io.Discard, srv.Client(), cmd.UpgradeParams{
		Origin:         srv.URL,
		RunningVersion: "0.7.0",
		ExecPath:       t.TempDir() + "/westyx",
		Version:        "",
		Channel:        "dev",
		Managed:        false,
		Force:          false,
		Interactive:    false,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "0.6.0-dev.3") {
		t.Errorf("output should name the channel latest, got: %q", got)
	}
	if !strings.Contains(got, "--force") {
		t.Errorf("output should mention --force escape hatch, got: %q", got)
	}
	// must NOT say "already up to date"
	if strings.Contains(strings.ToLower(got), "already up to date") {
		t.Errorf("channel-edge should not say 'already up to date', got: %q", got)
	}
}
