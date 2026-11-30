package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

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
	Auth     AuthConfig    `json:"auth"`
	Context  ContextConfig `json:"context"`
	Endpoint string        `json:"endpoint"`
}

type Store struct {
	dir string
}

// Open returns a Store rooted at os.UserConfigDir()/westyx.
func Open() (*Store, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	return OpenAt(filepath.Join(base, "westyx"))
}

// OpenAt returns a Store rooted at the given directory.
func OpenAt(dir string) (*Store, error) {
	return &Store{dir: dir}, nil
}

// Path returns the absolute path to config.json.
func (s *Store) Path() string {
	return filepath.Join(s.dir, "config.json")
}

// Load reads and deserialises config.json. Returns an empty Config if the
// file does not exist.
func (s *Store) Load() (*Config, error) {
	data, err := os.ReadFile(s.Path())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &Config{}, nil
		}
		return nil, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// Save serialises cfg and writes it atomically to config.json at mode 0600.
// The parent directory is created if it does not exist.
func (s *Store) Save(cfg *Config) error {
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}

	data, err := json.Marshal(cfg)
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
