package cmd

import (
	"testing"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/config"
)

func TestResolveTunnelConfigPrecedence(t *testing.T) {
	dir := t.TempDir()
	store, err := config.OpenAtProfile(dir, "default")
	if err != nil {
		t.Fatalf("OpenAtProfile: %v", err)
	}
	if err := store.Save(&config.Config{
		HubURL:      "wss://cfg.hub.local",
		ConnectorID: "cfg-conn",
		HubCACert:   "/cfg/hub-ca.pem",
		CACertFile:  "/cfg/ca.pem",
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Config values apply when flags and env vars are unset.
	t.Setenv("WESTYX_HUB_URL", "")
	t.Setenv("WESTYX_CONNECTOR_ID", "")
	t.Setenv("WESTYX_HUB_CA_CERT", "")
	t.Setenv("WESTYX_CA_CERT", "")
	c := &cobra.Command{}
	c.Flags().String("hub-url", "", "")
	if got := resolveHubURL(c, store); got != "wss://cfg.hub.local" {
		t.Fatalf("resolveHubURL(cfg) = %q", got)
	}
	if got := resolveConnectorID(store); got != "cfg-conn" {
		t.Fatalf("resolveConnectorID(cfg) = %q", got)
	}
	if got := resolveHubCACert(store); got != "/cfg/hub-ca.pem" {
		t.Fatalf("resolveHubCACert(cfg) = %q", got)
	}
	if got := resolveCACertFile(store); got != "/cfg/ca.pem" {
		t.Fatalf("resolveCACertFile(cfg) = %q", got)
	}

	// Env vars override config values.
	t.Setenv("WESTYX_HUB_URL", "wss://env.hub.local")
	t.Setenv("WESTYX_CONNECTOR_ID", "env-conn")
	t.Setenv("WESTYX_HUB_CA_CERT", "/env/hub-ca.pem")
	t.Setenv("WESTYX_CA_CERT", "/env/ca.pem")
	if got := resolveHubURL(c, store); got != "wss://env.hub.local" {
		t.Fatalf("resolveHubURL(env) = %q", got)
	}
	if got := resolveConnectorID(store); got != "env-conn" {
		t.Fatalf("resolveConnectorID(env) = %q", got)
	}
	if got := resolveHubCACert(store); got != "/env/hub-ca.pem" {
		t.Fatalf("resolveHubCACert(env) = %q", got)
	}
	if got := resolveCACertFile(store); got != "/env/ca.pem" {
		t.Fatalf("resolveCACertFile(env) = %q", got)
	}

	// --hub-url flag overrides env var and config.
	if err := c.Flags().Set("hub-url", "wss://flag.hub.local"); err != nil {
		t.Fatalf("set flag: %v", err)
	}
	if got := resolveHubURL(c, store); got != "wss://flag.hub.local" {
		t.Fatalf("resolveHubURL(flag) = %q", got)
	}
}
