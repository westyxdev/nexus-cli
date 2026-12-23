package cmd

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/httpclient"
	"github.com/westyxdev/wxnet/pkg/proto"
	"github.com/westyxdev/wxnet/pkg/tunnelclient"
)

var tunnelCmd = &cobra.Command{
	Use:   "tunnel",
	Short: "Manage wxnet cross-network tunnel enrollment and status",
}

var tunnelEnrollCmd = &cobra.Command{
	Use:   "enroll",
	Short: "Enroll this CLI profile with a single-use wxnet Tier 2 bootstrap token",
	Args:  noArgs("westyx tunnel enroll takes no positional arguments"),
	RunE: func(cmd *cobra.Command, _ []string) error {
		explicitProfile, err := resolveProfile(cmd)
		if err != nil {
			return err
		}
		store, err := config.OpenProfile(explicitProfile)
		if err != nil {
			return err
		}
		profileName, err := store.ProfileName()
		if err != nil {
			return err
		}
		store, err = config.OpenProfile(profileName)
		if err != nil {
			return err
		}

		hubURL := resolveHubURL(cmd, store)
		connectorID, _ := cmd.Flags().GetString("connector-id")
		if strings.TrimSpace(connectorID) == "" {
			connectorID = resolveConnectorID(store)
		}
		tokenID, _ := cmd.Flags().GetString("token-id")
		secretFile, _ := cmd.Flags().GetString("token-secret-file")
		secretStdin, _ := cmd.Flags().GetBool("token-secret-stdin")
		hubCACert, _ := cmd.Flags().GetString("hub-ca-cert")
		caCertFile, _ := cmd.Flags().GetString("ca-cert")
		format, _ := cmd.Flags().GetString("format")

		if strings.TrimSpace(hubCACert) == "" {
			hubCACert = resolveHubCACert(store)
		}
		if strings.TrimSpace(caCertFile) == "" {
			caCertFile = resolveCACertFile(store)
		}

		secret, err := readBootstrapSecret(secretFile, secretStdin, cmd.InOrStdin())
		if err != nil {
			return err
		}

		return RunTunnelEnroll(cmd.Context(), TunnelEnrollOptions{
			Store:       store,
			HubURL:      hubURL,
			ConnectorID: strings.TrimSpace(connectorID),
			TokenID:     strings.TrimSpace(tokenID),
			TokenSecret: secret,
			HubCACert:   strings.TrimSpace(hubCACert),
			CACertFile:  strings.TrimSpace(caCertFile),
			Format:      format,
			Out:         cmd.OutOrStdout(),
		})
	},
}

var tunnelStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show active profile wxnet tunnel configuration, certificate metadata, and connectivity",
	Args:  noArgs("westyx tunnel status takes no positional arguments"),
	RunE: func(cmd *cobra.Command, _ []string) error {
		explicitProfile, err := resolveProfile(cmd)
		if err != nil {
			return err
		}
		store, err := config.OpenProfile(explicitProfile)
		if err != nil {
			return err
		}
		profileName, err := store.ProfileName()
		if err != nil {
			return err
		}
		store, err = config.OpenProfile(profileName)
		if err != nil {
			return err
		}
		format, _ := cmd.Flags().GetString("format")
		return RunTunnelStatus(cmd.Context(), TunnelStatusOptions{
			Store:       store,
			HubURL:      resolveHubURL(cmd, store),
			ConnectorID: resolveConnectorID(store),
			HubCACert:   resolveHubCACert(store),
			CACertFile:  resolveCACertFile(store),
			Format:      format,
			Out:         cmd.OutOrStdout(),
		})
	},
}

func init() {
	tunnelEnrollCmd.Flags().String("connector-id", "", "Target wxnet connector ID")
	tunnelEnrollCmd.Flags().String("token-id", "", "Single-use Tier 2 bootstrap token UUID")
	tunnelEnrollCmd.Flags().String("token-secret-file", "", "Path to file containing bootstrap token secret")
	tunnelEnrollCmd.Flags().Bool("token-secret-stdin", false, "Read bootstrap token secret from stdin")
	tunnelEnrollCmd.Flags().String("hub-ca-cert", "", "Optional PEM CA bundle for verifying wxnet-hub TLS")
	tunnelEnrollCmd.Flags().String("ca-cert", "", "Optional PEM CA bundle for verifying Nexus E2E TLS (WESTYX_CA_CERT)")
	tunnelCmd.AddCommand(tunnelEnrollCmd, tunnelStatusCmd)
	rootCmd.AddCommand(tunnelCmd)
}

// TunnelEnrollOptions configures RunTunnelEnroll.
type TunnelEnrollOptions struct {
	Store       *config.Store
	HubURL      string
	ConnectorID string
	TokenID     string
	TokenSecret string
	HubCACert   string
	CACertFile  string
	Format      string
	Out         io.Writer
}

// TunnelEnrollResult is the secret-free summary emitted after enrollment.
type TunnelEnrollResult struct {
	Profile     string `json:"profile"`
	HubURL      string `json:"hub_url"`
	ConnectorID string `json:"connector_id,omitempty"`
	Role        string `json:"role,omitempty"`
	TenantID    string `json:"tenant_id,omitempty"`
	Serial      string `json:"serial,omitempty"`
	ExpiresAt   string `json:"expires_at,omitempty"`
	CertPath    string `json:"cert_path"`
	KeyPath     string `json:"key_path"`
	CAPath      string `json:"ca_path,omitempty"`
}

func readBootstrapSecret(secretFile string, secretStdin bool, stdin io.Reader) (string, error) {
	fileSet := strings.TrimSpace(secretFile) != ""
	if fileSet && secretStdin {
		return "", clierror.ErrUsage("specify only one of --token-secret-file or --token-secret-stdin")
	}
	if !fileSet && !secretStdin {
		return "", clierror.ErrUsage("one of --token-secret-file or --token-secret-stdin is required")
	}
	var raw []byte
	var err error
	if fileSet {
		raw, err = os.ReadFile(strings.TrimSpace(secretFile))
	} else {
		raw, err = io.ReadAll(io.LimitReader(stdin, 4096))
	}
	if err != nil {
		return "", fmt.Errorf("read bootstrap token secret: %w", err)
	}
	secret := strings.TrimSpace(string(raw))
	if secret == "" {
		return "", clierror.ErrUsage("bootstrap token secret is empty")
	}
	return secret, nil
}

// RunTunnelEnroll exchanges a Tier 2 bootstrap token for an mTLS client certificate,
// persists cert/key/CA at mode 0600 (0700 dir), and saves hub settings to config.json.
func RunTunnelEnroll(ctx context.Context, opts TunnelEnrollOptions) error {
	if opts.Store == nil {
		return errors.New("config store is required")
	}
	if strings.TrimSpace(opts.TokenID) == "" {
		return clierror.ErrUsage("--token-id is required")
	}
	if strings.TrimSpace(opts.TokenSecret) == "" {
		return clierror.ErrUsage("bootstrap token secret is required")
	}
	wsURL, httpBaseURL, err := httpclient.NormalizeHubURL(opts.HubURL)
	if err != nil {
		return clierror.ErrUsage(err.Error())
	}

	hubCAPath := strings.TrimSpace(opts.HubCACert)
	if hubCAPath != "" {
		if abs, absErr := filepath.Abs(hubCAPath); absErr == nil {
			hubCAPath = abs
		}
	}
	caCertPath := strings.TrimSpace(opts.CACertFile)
	if caCertPath != "" {
		if abs, absErr := filepath.Abs(caCertPath); absErr == nil {
			caCertPath = abs
		}
	}

	hubCAs, err := httpclient.LoadCAPool(hubCAPath, false)
	if err != nil {
		return err
	}
	if _, err := httpclient.LoadCAPool(caCertPath, true); err != nil {
		return err
	}

	certPath, keyPath, caPath, err := opts.Store.TunnelCertPaths()
	if err != nil {
		return err
	}
	// Verify the profile cert directory is writable before consuming the single-use token.
	certDir := filepath.Dir(certPath)
	if err := os.MkdirAll(certDir, 0700); err != nil {
		return fmt.Errorf("create tunnel certificate directory: %w", err)
	}
	probe, err := os.CreateTemp(certDir, ".write-check-*")
	if err != nil {
		return fmt.Errorf("tunnel certificate directory is not writable: %w", err)
	}
	_ = probe.Close()
	_ = os.Remove(probe.Name())

	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS13,
		RootCAs:    hubCAs,
	}
	certPEM, keyPEM, caPEM, err := tunnelclient.Enroll(ctx, httpBaseURL, opts.ConnectorID, opts.TokenID, opts.TokenSecret, tlsCfg)
	if err != nil {
		return fmt.Errorf("tunnel enrollment failed: %w", err)
	}

	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil || len(pair.Certificate) == 0 {
		return fmt.Errorf("enrolled certificate/key pair is invalid: %w", err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return fmt.Errorf("parse enrolled certificate: %w", err)
	}
	role, tenantID, _, err := proto.ParseClientCertSANs(leaf)
	if err != nil {
		return fmt.Errorf("enrolled certificate SANs are invalid: %w", err)
	}

	if err := httpclient.PersistCertPairAtomic(certPath, keyPath, certPEM, keyPEM); err != nil {
		return err
	}
	writtenCAPath := ""
	if len(strings.TrimSpace(string(caPEM))) > 0 {
		if err := config.WriteFileAtomic(caPath, caPEM, 0600); err != nil {
			return fmt.Errorf("write tunnel CA certificate: %w", err)
		}
		writtenCAPath = caPath
	}

	cfg, err := opts.Store.Load()
	if err != nil {
		return err
	}
	cfg.HubURL = wsURL
	cfg.ConnectorID = opts.ConnectorID
	cfg.HubCACert = hubCAPath
	cfg.CACertFile = caCertPath
	if err := opts.Store.Save(cfg); err != nil {
		return err
	}

	profileName, _ := opts.Store.ProfileName()
	result := TunnelEnrollResult{
		Profile:     profileName,
		HubURL:      wsURL,
		ConnectorID: opts.ConnectorID,
		Role:        role,
		TenantID:    tenantID,
		Serial:      leaf.SerialNumber.Text(16),
		ExpiresAt:   leaf.NotAfter.UTC().Format(time.RFC3339),
		CertPath:    certPath,
		KeyPath:     keyPath,
		CAPath:      writtenCAPath,
	}

	if opts.Format == "json" {
		return json.NewEncoder(opts.Out).Encode(result)
	}
	fmt.Fprintf(opts.Out, "✓ Enrolled wxnet tunnel certificate for profile %q\n", result.Profile)
	fmt.Fprintf(opts.Out, "  Hub URL:      %s\n", result.HubURL)
	if result.ConnectorID != "" {
		fmt.Fprintf(opts.Out, "  Connector ID: %s\n", result.ConnectorID)
	}
	if result.Role != "" {
		fmt.Fprintf(opts.Out, "  Role:         %s\n", result.Role)
	}
	if result.Serial != "" {
		fmt.Fprintf(opts.Out, "  Serial:       %s\n", result.Serial)
	}
	if result.ExpiresAt != "" {
		fmt.Fprintf(opts.Out, "  Expires At:   %s\n", result.ExpiresAt)
	}
	fmt.Fprintf(opts.Out, "  Certificate:  %s\n", result.CertPath)
	return nil
}

// TunnelStatusOptions configures RunTunnelStatus.
type TunnelStatusOptions struct {
	Store       *config.Store
	HubURL      string
	ConnectorID string
	HubCACert   string
	CACertFile  string
	Format      string
	Out         io.Writer
}

// TunnelStatusReport describes the active profile's wxnet configuration and live hub health.
type TunnelStatusReport struct {
	Profile      string `json:"profile"`
	HubURL       string `json:"hub_url,omitempty"`
	ConnectorID  string `json:"connector_id,omitempty"`
	AuthMode     string `json:"auth_mode"`
	CertRole     string `json:"cert_role,omitempty"`
	CertSerial   string `json:"cert_serial,omitempty"`
	CertExpires  string `json:"cert_expires_at,omitempty"`
	CertExpired  bool   `json:"cert_expired,omitempty"`
	HubReachable bool   `json:"hub_reachable"`
	HubStatus    string `json:"hub_status"`
}

// RunTunnelStatus inspects the active profile's wxnet configuration, enrolled
// Tier 2 certificate (if any), and performs a lightweight hub /healthz probe.
func RunTunnelStatus(ctx context.Context, opts TunnelStatusOptions) error {
	profileName, err := opts.Store.ProfileName()
	if err != nil {
		return err
	}
	report := TunnelStatusReport{
		Profile:     profileName,
		HubURL:      httpclient.RedactHubURL(opts.HubURL),
		ConnectorID: opts.ConnectorID,
		AuthMode:    "unconfigured",
		HubStatus:   "unconfigured",
	}

	if opts.HubURL != "" {
		report.AuthMode = "ticket"
		certPath, keyPath, _, pathErr := opts.Store.TunnelCertPaths()
		if pathErr == nil {
			if info, certErr := httpclient.InspectClientCert(certPath, keyPath); certErr == nil {
				report.CertRole = info.Role
				report.CertSerial = info.Leaf.SerialNumber.Text(16)
				report.CertExpires = info.Leaf.NotAfter.UTC().Format(time.RFC3339)
				report.CertExpired = info.Expired
				if !info.Expired {
					report.AuthMode = info.Role + " (mTLS)"
				} else {
					report.AuthMode = info.Role + " (expired - falling back to ticket)"
				}
			}
		}

		_, httpBaseURL, normErr := httpclient.NormalizeHubURL(opts.HubURL)
		if normErr != nil {
			report.HubStatus = "invalid hub_url: " + normErr.Error()
		} else {
			hubCAs, caErr := httpclient.LoadCAPool(opts.HubCACert, false)
			if caErr != nil {
				report.HubStatus = "ca error: " + caErr.Error()
			} else {
				reachable, status := probeHubHealth(ctx, httpBaseURL, hubCAs)
				report.HubReachable = reachable
				report.HubStatus = status
			}
		}
	}

	if opts.Format == "json" {
		return json.NewEncoder(opts.Out).Encode(report)
	}
	tw := tabwriter.NewWriter(opts.Out, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "PROFILE\t%s\n", report.Profile)
	fmt.Fprintf(tw, "HUB URL\t%s\n", emptyDash(report.HubURL))
	fmt.Fprintf(tw, "CONNECTOR ID\t%s\n", emptyDash(report.ConnectorID))
	fmt.Fprintf(tw, "AUTH MODE\t%s\n", report.AuthMode)
	if report.CertSerial != "" {
		fmt.Fprintf(tw, "CERT SERIAL\t%s\n", report.CertSerial)
		fmt.Fprintf(tw, "CERT EXPIRES\t%s\n", report.CertExpires)
	}
	fmt.Fprintf(tw, "HUB STATUS\t%s\n", report.HubStatus)
	return tw.Flush()
}

func probeHubHealth(ctx context.Context, httpBaseURL string, hubCAs *x509.CertPool) (bool, string) {
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	hc := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: hubCAs},
		},
	}
	defer hc.CloseIdleConnections()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, strings.TrimRight(httpBaseURL, "/")+"/healthz", nil)
	if err != nil {
		return false, err.Error()
	}
	resp, err := hc.Do(req)
	if err != nil {
		return false, "unreachable: " + err.Error()
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return true, fmt.Sprintf("reachable (%d)", resp.StatusCode)
	}
	return false, fmt.Sprintf("unhealthy (%d)", resp.StatusCode)
}

func emptyDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
