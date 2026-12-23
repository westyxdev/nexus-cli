package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

// DefaultProfile is the profile name used when no profile is specified and for
// migrated v1 config.json files.
const DefaultProfile = "default"

var profileNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

// ValidateProfileName checks that name is a valid profile identifier.
func ValidateProfileName(name string) error {
	if !profileNameRe.MatchString(name) {
		return fmt.Errorf("invalid profile name %q: must match ^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$", name)
	}
	return nil
}

type NamedRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type AuthConfig struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	ExpiresAt    time.Time `json:"expires_at"`
	UserEmail    string    `json:"user_email"`
}

type ContextConfig struct {
	Tenant      NamedRef `json:"tenant"`
	Project     NamedRef `json:"project"`
	Environment string   `json:"environment,omitempty"`
}

type Config struct {
	Auth        AuthConfig    `json:"auth"`
	Context     ContextConfig `json:"context"`
	Endpoint    string        `json:"endpoint"`
	HubURL      string        `json:"hub_url,omitempty"`
	ConnectorID string        `json:"connector_id,omitempty"`
	HubCACert   string        `json:"hub_ca_cert,omitempty"`
	CACertFile  string        `json:"ca_cert_file,omitempty"`
}

type configFile struct {
	ActiveProfile string             `json:"active_profile"`
	Profiles      map[string]*Config `json:"profiles"`
}

// ProfileSummary describes a stored profile for listing commands.
type ProfileSummary struct {
	Name      string    `json:"name"`
	Active    bool      `json:"active"`
	UserEmail string    `json:"user_email,omitempty"`
	Tenant    *NamedRef `json:"tenant,omitempty"`
	Endpoint  string    `json:"endpoint,omitempty"`
}

type Store struct {
	dir     string
	profile string
}

// Open returns a Store rooted at os.UserConfigDir()/westyx using the active profile.
func Open() (*Store, error) {
	return OpenProfile("")
}

// OpenProfile returns a Store rooted at os.UserConfigDir()/westyx scoped to profile
// (or the active profile when profile is empty).
func OpenProfile(profile string) (*Store, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	return OpenAtProfile(filepath.Join(base, "westyx"), profile)
}

// OpenAt returns a Store rooted at dir using the active profile.
func OpenAt(dir string) (*Store, error) {
	return OpenAtProfile(dir, "")
}

// OpenAtProfile returns a Store rooted at dir scoped to profile (or the active
// profile when profile is empty).
func OpenAtProfile(dir, profile string) (*Store, error) {
	if profile != "" {
		if err := ValidateProfileName(profile); err != nil {
			return nil, err
		}
	}
	return &Store{dir: dir, profile: profile}, nil
}

// Path returns the absolute path to config.json.
func (s *Store) Path() string {
	return filepath.Join(s.dir, "config.json")
}

// Dir returns the directory containing config.json.
func (s *Store) Dir() string {
	return s.dir
}

// ProfileTunnelCertPaths returns the per-profile Tier 2 mTLS certificate, key,
// and CA paths under os.UserConfigDir()/westyx/profiles/<profile>/.
func ProfileTunnelCertPaths(profile string) (certPath, keyPath, caPath string, err error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", "", "", err
	}
	return ProfileTunnelCertPathsAt(filepath.Join(base, "westyx"), profile)
}

// ProfileTunnelCertPathsAt returns the per-profile Tier 2 mTLS certificate, key,
// and CA paths under baseDir/profiles/<profile>/.
func ProfileTunnelCertPathsAt(baseDir, profile string) (certPath, keyPath, caPath string, err error) {
	if profile == "" {
		profile = DefaultProfile
	}
	if err := ValidateProfileName(profile); err != nil {
		return "", "", "", err
	}
	dir := filepath.Join(baseDir, "profiles", profile)
	return filepath.Join(dir, "client.crt"), filepath.Join(dir, "client.key"), filepath.Join(dir, "ca.crt"), nil
}

// TunnelCertPaths returns the Tier 2 mTLS certificate, key, and CA paths for
// this Store's effective profile.
func (s *Store) TunnelCertPaths() (certPath, keyPath, caPath string, err error) {
	name, err := s.ProfileName()
	if err != nil {
		return "", "", "", err
	}
	return ProfileTunnelCertPathsAt(s.dir, name)
}

// WriteFileAtomic creates the parent directory with mode 0700 and atomically
// writes data to path with filePerm.
func WriteFileAtomic(path string, data []byte, filePerm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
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
	if err := os.Chmod(tmpPath, filePerm); err != nil {
		os.Remove(tmpPath) //nolint:errcheck
		return err
	}
	return os.Rename(tmpPath, path)
}

func (s *Store) loadFile() (*configFile, error) {
	data, err := os.ReadFile(s.Path())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &configFile{Profiles: map[string]*Config{}}, nil
		}
		return nil, err
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	if _, hasProfiles := raw["profiles"]; hasProfiles {
		var cf configFile
		if err := json.Unmarshal(data, &cf); err != nil {
			return nil, err
		}
		if cf.Profiles == nil {
			cf.Profiles = map[string]*Config{}
		}
		return &cf, nil
	}

	// Transparent v1 -> v2 migration in memory; persisted on the next Save.
	var v1 Config
	if err := json.Unmarshal(data, &v1); err != nil {
		return nil, err
	}
	return &configFile{
		ActiveProfile: DefaultProfile,
		Profiles: map[string]*Config{
			DefaultProfile: &v1,
		},
	}, nil
}

func (s *Store) resolveTargetProfile(cf *configFile) string {
	if s.profile != "" {
		return s.profile
	}
	if cf != nil && cf.ActiveProfile != "" {
		return cf.ActiveProfile
	}
	return DefaultProfile
}

// ProfileName returns the effective profile name for this Store.
func (s *Store) ProfileName() (string, error) {
	cf, err := s.loadFile()
	if err != nil {
		return "", err
	}
	return s.resolveTargetProfile(cf), nil
}

// ActiveProfile returns the persisted active profile name, or "" if none is set.
func (s *Store) ActiveProfile() (string, error) {
	cf, err := s.loadFile()
	if err != nil {
		return "", err
	}
	return cf.ActiveProfile, nil
}

// HasProfile reports whether name exists in config.json.
func (s *Store) HasProfile(name string) (bool, error) {
	cf, err := s.loadFile()
	if err != nil {
		return false, err
	}
	_, ok := cf.Profiles[name]
	return ok, nil
}

// Load reads and deserialises config.json for the Store's target profile.
// Returns an empty Config if the file or profile does not exist.
func (s *Store) Load() (*Config, error) {
	cf, err := s.loadFile()
	if err != nil {
		return nil, err
	}
	name := s.resolveTargetProfile(cf)
	if cfg, ok := cf.Profiles[name]; ok && cfg != nil {
		copyCfg := *cfg
		return &copyCfg, nil
	}
	return &Config{}, nil
}

// Save updates the Store's target profile and writes config.json atomically at mode 0600.
func (s *Store) Save(cfg *Config) error {
	cf, err := s.loadFile()
	if err != nil {
		return err
	}
	if cfg == nil {
		cfg = &Config{}
	}
	name := s.resolveTargetProfile(cf)
	if cf.ActiveProfile == "" {
		cf.ActiveProfile = name
	}
	copyCfg := *cfg
	cf.Profiles[name] = &copyCfg
	return s.writeFile(cf)
}

// ListProfiles returns all stored profiles sorted alphabetically by name.
func (s *Store) ListProfiles() ([]ProfileSummary, error) {
	cf, err := s.loadFile()
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(cf.Profiles))
	for name := range cf.Profiles {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]ProfileSummary, 0, len(names))
	for _, name := range names {
		cfg := cf.Profiles[name]
		if cfg == nil {
			cfg = &Config{}
		}
		var tenant *NamedRef
		if cfg.Context.Tenant.ID != "" || cfg.Context.Tenant.Name != "" {
			t := cfg.Context.Tenant
			tenant = &t
		}
		out = append(out, ProfileSummary{
			Name:      name,
			Active:    name == cf.ActiveProfile,
			UserEmail: cfg.Auth.UserEmail,
			Tenant:    tenant,
			Endpoint:  cfg.Endpoint,
		})
	}
	return out, nil
}

// SetActiveProfile switches active_profile to name if it exists in config.json.
func (s *Store) SetActiveProfile(name string) error {
	if err := ValidateProfileName(name); err != nil {
		return err
	}
	cf, err := s.loadFile()
	if err != nil {
		return err
	}
	if _, ok := cf.Profiles[name]; !ok {
		return fmt.Errorf("profile %q does not exist", name)
	}
	cf.ActiveProfile = name
	return s.writeFile(cf)
}

// DeleteProfile removes name from config.json and updates active_profile if needed.
func (s *Store) DeleteProfile(name string) error {
	if err := ValidateProfileName(name); err != nil {
		return err
	}
	cf, err := s.loadFile()
	if err != nil {
		return err
	}
	if _, ok := cf.Profiles[name]; !ok {
		return fmt.Errorf("profile %q does not exist", name)
	}
	delete(cf.Profiles, name)
	if cf.ActiveProfile == name {
		if _, ok := cf.Profiles[DefaultProfile]; ok {
			cf.ActiveProfile = DefaultProfile
		} else if len(cf.Profiles) > 0 {
			names := make([]string, 0, len(cf.Profiles))
			for n := range cf.Profiles {
				names = append(names, n)
			}
			sort.Strings(names)
			cf.ActiveProfile = names[0]
		} else {
			cf.ActiveProfile = ""
		}
	}
	return s.writeFile(cf)
}

func (s *Store) writeFile(cf *configFile) error {
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}

	data, err := json.Marshal(cf)
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(s.dir, "config-*.json.tmp")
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
	if err := os.Chmod(tmpPath, 0600); err != nil {
		os.Remove(tmpPath) //nolint:errcheck
		return err
	}
	return os.Rename(tmpPath, s.Path())
}
