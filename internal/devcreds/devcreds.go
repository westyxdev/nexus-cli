// Package devcreds manages Developer WIF credentials stored in dev-credentials.json.
package devcreds

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ErrLegacyFormat reports that only the pre-JSON dev-credentials.yaml is present.
// The token it holds is short-lived, so re-running `westyx dev setup` is the whole
// migration; nothing parses the old file.
var ErrLegacyFormat = errors.New("developer credentials are in the superseded YAML format")

// Entry holds one Developer WIF credential entry.
//
// Field names are a cross-repo contract: every Nexus SDK reads this file to find
// a developer credential, so a rename here breaks all of them at once.
type Entry struct {
	ServiceID    string    `json:"service_id"`
	ServiceName  string    `json:"service_name"`
	TenantID     string    `json:"tenant_id"`
	ProjectID    string    `json:"project_id"`
	Endpoint     string    `json:"endpoint"`
	Token        string    `json:"token"`
	ExpiresAt    time.Time `json:"expires_at"`
	Environments []string  `json:"environments"`
	ServiceKind  string    `json:"service_kind,omitempty"`
	ServiceEnv   string    `json:"service_env,omitempty"`
	Profile      string    `json:"profile,omitempty"`
}

// Reaches reports whether the session covers env. An unknown environment or a credential without
// a list (an older CLI wrote it) is not a known mismatch.
func (e Entry) Reaches(env string) bool {
	return env == "" || len(e.Environments) == 0 || slices.Contains(e.Environments, env)
}

type credFile struct {
	Version     int     `json:"version"`
	Credentials []Entry `json:"credentials"`
}

// Path returns the absolute path to dev-credentials.json under dir.
func Path(dir string) string {
	return filepath.Join(dir, "dev-credentials.json")
}

// LegacyPath returns the path to the superseded dev-credentials.yaml under dir.
func LegacyPath(dir string) string {
	return filepath.Join(dir, "dev-credentials.yaml")
}

// Load reads dev-credentials.json from dir and returns the entry list.
// Returns (nil, nil) when no credentials file exists, and ErrLegacyFormat when
// only the superseded YAML file is present.
func Load(dir string) ([]Entry, error) {
	data, err := os.ReadFile(Path(dir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if _, statErr := os.Stat(LegacyPath(dir)); statErr == nil {
				return nil, fmt.Errorf("%w: %s - run `westyx dev setup` to re-issue",
					ErrLegacyFormat, LegacyPath(dir))
			}
			return nil, nil
		}
		return nil, err
	}
	var f credFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, err
	}
	return f.Credentials, nil
}

// Save writes entries to dev-credentials.json under dir atomically at mode 0600.
// The parent directory is created if it does not exist. A superseded YAML file is
// removed once the JSON one is in place, so Load cannot report a stale format.
func Save(dir string, entries []Entry) error {
	if entries == nil {
		entries = []Entry{}
	}
	f := credFile{Version: 1, Credentials: entries}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "dev-credentials-*.json.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()        //nolint:errcheck
		os.Remove(tmpPath) //nolint:errcheck
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath) //nolint:errcheck
		return err
	}
	// Applied before the rename: a chmod afterwards leaves a window in which the
	// token is world-readable.
	if err := os.Chmod(tmpPath, 0600); err != nil {
		os.Remove(tmpPath) //nolint:errcheck
		return err
	}
	if err := os.Rename(tmpPath, Path(dir)); err != nil {
		os.Remove(tmpPath) //nolint:errcheck
		return err
	}
	if err := os.Remove(LegacyPath(dir)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// EffectiveProfile normalizes an empty profile name to "default".
func EffectiveProfile(profile string) string {
	if strings.TrimSpace(profile) == "" {
		return "default"
	}
	return profile
}

// Upsert replaces the entry matching (service_id, endpoint), or appends.
// Uniqueness stays keyed on (service_id, endpoint) because Nexus SDKs locate
// entries solely by endpoint; Entry.Profile tracks which profile issued it.
func Upsert(entries []Entry, e Entry) []Entry {
	for i, existing := range entries {
		if existing.ServiceID == e.ServiceID && existing.Endpoint == e.Endpoint {
			entries[i] = e
			return entries
		}
	}
	return append(entries, e)
}

// FilterByProfile returns entries belonging to profile (empty normalizes to "default").
func FilterByProfile(entries []Entry, profile string) []Entry {
	target := EffectiveProfile(profile)
	out := entries[:0:0]
	for _, e := range entries {
		if EffectiveProfile(e.Profile) == target {
			out = append(out, e)
		}
	}
	return out
}

// RemoveByProfile returns entries not belonging to profile (empty normalizes to "default").
func RemoveByProfile(entries []Entry, profile string) []Entry {
	target := EffectiveProfile(profile)
	out := entries[:0:0]
	for _, e := range entries {
		if EffectiveProfile(e.Profile) != target {
			out = append(out, e)
		}
	}
	return out
}

// RemoveByService removes entries whose service_id or service_name matches idOrName.
func RemoveByService(entries []Entry, idOrName string) []Entry {
	out := entries[:0:0]
	for _, e := range entries {
		if e.ServiceID != idOrName && e.ServiceName != idOrName {
			out = append(out, e)
		}
	}
	return out
}

// RemoveByServiceInProfile removes entries matching idOrName within profile.
func RemoveByServiceInProfile(entries []Entry, idOrName, profile string) []Entry {
	target := EffectiveProfile(profile)
	out := entries[:0:0]
	for _, e := range entries {
		if (e.ServiceID == idOrName || e.ServiceName == idOrName) && EffectiveProfile(e.Profile) == target {
			continue
		}
		out = append(out, e)
	}
	return out
}

// RemoveAll returns an empty slice (caller should Save the result).
func RemoveAll(_ []Entry) []Entry {
	return []Entry{}
}

// SessionMargin refuses a session about to expire: a long-running process that loses its
// credential minutes in fails in a way that is much harder to read than this check.
const SessionMargin = 5 * time.Minute

// Usable returns the credential for endpoint when it has a token valid for at least SessionMargin.
// The fix named in the error is always dev setup, which itself asks for a login when needed.
func Usable(entries []Entry, endpoint, name string, now time.Time) (Entry, error) {
	fix := fmt.Sprintf("run 'westyx dev setup --service=%s'", name)
	host := EndpointHost(endpoint)
	for _, e := range entries {
		if EndpointHost(e.Endpoint) != host {
			continue
		}
		switch {
		case e.Token == "":
			return Entry{}, fmt.Errorf("the Developer WIF credential for %q has no token - %s", name, fix)
		case !e.ExpiresAt.After(now.Add(SessionMargin)):
			return Entry{}, fmt.Errorf("the Developer WIF session for %q expired at %s - %s", name, e.ExpiresAt.Local().Format("2006-01-02 15:04"), fix)
		default:
			return e, nil
		}
	}
	return Entry{}, fmt.Errorf("no Developer WIF credential for %q - %s", name, fix)
}

// EndpointHost matches entries the way the SDKs do: by host and port, so a trailing slash or a
// scheme difference does not hide a credential.
func EndpointHost(endpoint string) string {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || u.Host == "" {
		return strings.ToLower(strings.TrimSpace(endpoint))
	}
	return strings.ToLower(u.Host)
}
