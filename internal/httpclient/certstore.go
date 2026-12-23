package httpclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/wxnet/pkg/proto"
	"github.com/westyxdev/wxnet/pkg/tunnelclient"
)

// BundlePath returns the single-file combined PEM path stored alongside certPath.
func BundlePath(certPath string) string {
	return filepath.Join(filepath.Dir(certPath), "client.pem")
}

// IsCertPastHalfLife reports whether leaf has crossed 50% of its validity window.
func IsCertPastHalfLife(leaf *x509.Certificate) bool {
	if leaf == nil {
		return false
	}
	lifetime := leaf.NotAfter.Sub(leaf.NotBefore)
	if lifetime <= 0 {
		return true
	}
	return !time.Now().Before(leaf.NotBefore.Add(lifetime / 2))
}

// PersistCertPairAtomic validates certPEM/keyPEM as a matching pair, acquires a
// cross-process lock file in the profile directory, writes a single combined
// 0600 client.pem bundle atomically, and updates certPath/keyPath at mode 0600.
func PersistCertPairAtomic(certPath, keyPath string, certPEM, keyPEM []byte) error {
	_, err := persistCertPairLocked(certPath, keyPath, "", certPEM, keyPEM)
	return err
}

// PersistRotatedCertPairAtomic writes a rotated cert/key pair only if the
// certificate currently on disk still matches expectedSerial (preventing a
// long-running process from overwriting a newer enrollment or recreating a
// deleted profile's key).
func PersistRotatedCertPairAtomic(certPath, keyPath, expectedSerial string, certPEM, keyPEM []byte) (bool, error) {
	return persistCertPairLocked(certPath, keyPath, expectedSerial, certPEM, keyPEM)
}

func persistCertPairLocked(certPath, keyPath, expectedSerial string, certPEM, keyPEM []byte) (bool, error) {
	if _, err := tls.X509KeyPair(certPEM, keyPEM); err != nil {
		return false, fmt.Errorf("refusing to persist mismatched cert/key pair: %w", err)
	}
	dir := filepath.Dir(certPath)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return false, err
	}

	lockPath := filepath.Join(dir, ".rotate.lock")
	lf, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return false, fmt.Errorf("open cert lock file: %w", err)
	}
	defer lf.Close() //nolint:errcheck
	if err := lockFile(lf); err != nil {
		return false, fmt.Errorf("acquire cert lock: %w", err)
	}
	defer unlockFile(lf) //nolint:errcheck

	if expectedSerial != "" {
		cur, err := InspectClientCert(certPath, keyPath)
		if err != nil {
			// Deleted or replaced with unreadable state; do not recreate.
			return false, nil
		}
		if cur.Leaf.SerialNumber.Text(16) != expectedSerial {
			return false, nil
		}
	}

	var bundle bytes.Buffer
	bundle.Write(certPEM)
	if len(certPEM) > 0 && certPEM[len(certPEM)-1] != '\n' {
		bundle.WriteByte('\n')
	}
	bundle.Write(keyPEM)
	if len(keyPEM) > 0 && keyPEM[len(keyPEM)-1] != '\n' {
		bundle.WriteByte('\n')
	}

	if err := config.WriteFileAtomic(BundlePath(certPath), bundle.Bytes(), 0600); err != nil {
		return false, fmt.Errorf("write combined cert bundle: %w", err)
	}
	if certPath != "" {
		if err := config.WriteFileAtomic(certPath, certPEM, 0600); err != nil {
			return false, fmt.Errorf("write client certificate: %w", err)
		}
	}
	if keyPath != "" {
		if err := config.WriteFileAtomic(keyPath, keyPEM, 0600); err != nil {
			return false, fmt.Errorf("write client private key: %w", err)
		}
	}
	return true, nil
}

// RenewOptions configures RenewCertIfDue.
type RenewOptions struct {
	HTTPBaseURL string
	ConnectorID string
	CertPath    string
	KeyPath     string
	HubCAs      *x509.CertPool
	Logger      *slog.Logger
}

// RenewCertIfDue renews an enrolled Tier 2 certificate immediately when it is
// past 50% of its validity window so short-lived CLI invocations never let an
// enrollment silently expire. Falls back to info on renewal errors.
func RenewCertIfDue(ctx context.Context, info *ClientCertInfo, opts RenewOptions) *ClientCertInfo {
	if info == nil || info.Expired || !IsCertPastHalfLife(info.Leaf) || opts.HTTPBaseURL == "" {
		return info
	}
	renewCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	oldSerial := info.Leaf.SerialNumber.Text(16)
	certPEM, keyPEM, err := tunnelclient.Renew(renewCtx, opts.HTTPBaseURL, opts.ConnectorID, info.Certificate, opts.HubCAs)
	if err != nil {
		if opts.Logger != nil {
			opts.Logger.Warn("overdue wxnet certificate renewal failed, continuing with current certificate", "error", err)
		}
		return info
	}
	renewed := parseRenewedCertInfo(certPEM, keyPEM, opts.Logger)
	if renewed == nil {
		return info
	}
	return persistRenewedOrFallback(info, renewed, oldSerial, certPEM, keyPEM, opts)
}

func parseRenewedCertInfo(certPEM, keyPEM []byte, log *slog.Logger) *ClientCertInfo {
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil || len(pair.Certificate) == 0 {
		if log != nil {
			log.Warn("renewed wxnet certificate failed validation", "error", err)
		}
		return nil
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil
	}
	pair.Leaf = leaf
	role, tenantID, slugs, err := proto.ParseClientCertSANs(leaf)
	if err != nil {
		return nil
	}
	return &ClientCertInfo{
		Certificate:  pair,
		Leaf:         leaf,
		Role:         role,
		TenantID:     tenantID,
		AllowedSlugs: slugs,
		Expired:      !time.Now().Before(leaf.NotAfter),
	}
}

func persistRenewedOrFallback(prev, renewed *ClientCertInfo, oldSerial string, certPEM, keyPEM []byte, opts RenewOptions) *ClientCertInfo {
	updated, err := PersistRotatedCertPairAtomic(opts.CertPath, opts.KeyPath, oldSerial, certPEM, keyPEM)
	if err != nil {
		if opts.Logger != nil {
			opts.Logger.Error("failed to persist renewed wxnet client certificate", "error", err)
		}
		return prev
	}
	if !updated {
		if fresh, fErr := InspectClientCert(opts.CertPath, opts.KeyPath); fErr == nil && !fresh.Expired {
			return fresh
		}
		return prev
	}
	return renewed
}

// NewCertRotationHandler returns an onRotated callback for tunnelclient.CertRotator
// that atomically persists the rotated pair only when the on-disk serial still
// matches the last known serial, then reconnects the active client.
func NewCertRotationHandler(certPath, keyPath, initialSerial string, getClient func() *tunnelclient.Client, log *slog.Logger) func(certPEM, keyPEM []byte) {
	var serialMu sync.Mutex
	expectedSerial := initialSerial
	return func(certPEM, keyPEM []byte) {
		if certPath != "" || keyPath != "" {
			serialMu.Lock()
			expectedSerial = persistAndAdvanceSerial(certPath, keyPath, expectedSerial, certPEM, keyPEM, log)
			serialMu.Unlock()
		}
		if getClient != nil {
			if c := getClient(); c != nil {
				c.Reconnect()
			}
		}
	}
}

func persistAndAdvanceSerial(certPath, keyPath, curSerial string, certPEM, keyPEM []byte, log *slog.Logger) string {
	updated, err := PersistRotatedCertPairAtomic(certPath, keyPath, curSerial, certPEM, keyPEM)
	if err != nil {
		if log != nil {
			log.Error("failed to persist rotated wxnet client certificate", "error", err)
		}
		return curSerial
	}
	if !updated {
		return curSerial
	}
	if pair, pErr := tls.X509KeyPair(certPEM, keyPEM); pErr == nil && len(pair.Certificate) > 0 {
		if leaf, lErr := x509.ParseCertificate(pair.Certificate[0]); lErr == nil {
			return leaf.SerialNumber.Text(16)
		}
	}
	return curSerial
}
