package httpclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"strings"

	"github.com/westyxdev/wxnet/pkg/tunnelclient"
)

// TicketMinter mints a fresh short-lived wxnet-hub bearer ticket.
type TicketMinter func(ctx context.Context) (string, error)

// NewTicketAuth returns a BearerTokenAuth that always mints a fresh ticket on
// dial and reconnect so long-lived sessions never reuse an expiring ticket.
func NewTicketAuth(minter TicketMinter, hubCAs *x509.CertPool) *tunnelclient.BearerTokenAuth {
	return &tunnelclient.BearerTokenAuth{
		TokenFunc: func(ctx context.Context) (string, error) {
			if minter == nil {
				return "", errors.New("wxnet: tunnel ticket minter is not configured")
			}
			tok, err := minter(ctx)
			if err != nil {
				return "", err
			}
			tok = strings.TrimSpace(tok)
			if tok == "" {
				return "", errors.New("wxnet: tunnel ticket minter returned empty token")
			}
			return tok, nil
		},
		BaseTLS: &tls.Config{
			MinVersion: tls.VersionTLS13,
			RootCAs:    hubCAs,
		},
	}
}
