package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/devcreds"
)

var devStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show Developer WIF credential state",
	RunE: func(cmd *cobra.Command, args []string) error {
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
		entries, err := devcreds.Load(store.Dir())
		if err != nil {
			return err
		}
		all, _ := cmd.Flags().GetBool("all")
		if !all && entries != nil {
			entries = devcreds.FilterByProfile(entries, profileName)
		}
		format, _ := cmd.Flags().GetString("format")
		return RunDevStatusWithOptions(entries, os.Stdout, format, all)
	},
}

func init() {
	devStatusCmd.Flags().Bool("all", false, "Show Developer WIF credentials across all profiles")
	devCmd.AddCommand(devStatusCmd)
}

// RunDevStatus renders the credential list. Accepts nil (absent file) or empty slice.
func RunDevStatus(entries []devcreds.Entry, out io.Writer, format string) error {
	return RunDevStatusWithOptions(entries, out, format, false)
}

// RunDevStatusWithOptions renders the credential list, optionally including a
// profile column when showAll is true.
func RunDevStatusWithOptions(entries []devcreds.Entry, out io.Writer, format string, showAll bool) error {
	now := time.Now()
	switch format {
	case "json":
		if entries == nil {
			entries = []devcreds.Entry{}
		}
		return devStatusJSON(entries, out, now)
	case "plain":
		if len(entries) == 0 {
			return nil
		}
		return devStatusPlain(entries, out, now, showAll)
	default:
		if len(entries) == 0 {
			fmt.Fprintln(out, "No Developer WIF credentials configured. Run `westyx dev setup --service=<name>`.")
			return nil
		}
		return devStatusTable(entries, out, now, showAll)
	}
}

func devStatusTable(entries []devcreds.Entry, out io.Writer, now time.Time, showAll bool) error {
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	if showAll {
		fmt.Fprintln(tw, "PROFILE\tSERVICE\tENDPOINT\tEXPIRES\tSTATUS")
		for _, e := range entries {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
				devcreds.EffectiveProfile(e.Profile),
				e.ServiceName,
				e.Endpoint,
				formatExpiry(e.ExpiresAt, now),
				credStatus(e, now),
			)
		}
		return tw.Flush()
	}
	fmt.Fprintln(tw, "SERVICE\tENDPOINT\tEXPIRES\tSTATUS")
	for _, e := range entries {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n",
			e.ServiceName,
			e.Endpoint,
			formatExpiry(e.ExpiresAt, now),
			credStatus(e, now),
		)
	}
	return tw.Flush()
}

func devStatusPlain(entries []devcreds.Entry, out io.Writer, now time.Time, showAll bool) error {
	for _, e := range entries {
		if showAll {
			fmt.Fprintf(out, "%s\t%s\t%s\t%s\n", devcreds.EffectiveProfile(e.Profile), e.ServiceName, e.Endpoint, credStatus(e, now))
		} else {
			fmt.Fprintf(out, "%s\t%s\t%s\n", e.ServiceName, e.Endpoint, credStatus(e, now))
		}
	}
	return nil
}

func devStatusJSON(entries []devcreds.Entry, out io.Writer, now time.Time) error {
	type row struct {
		Profile      string   `json:"profile"`
		ServiceID    string   `json:"service_id"`
		ServiceName  string   `json:"service_name"`
		TenantID     string   `json:"tenant_id"`
		ProjectID    string   `json:"project_id"`
		Endpoint     string   `json:"endpoint"`
		HasToken     bool     `json:"has_token"`
		ExpiresAt    string   `json:"expires_at"`
		Environments []string `json:"environments"`
		Status       string   `json:"status"`
	}
	rows := make([]row, len(entries))
	for i, e := range entries {
		rows[i] = row{
			Profile:      devcreds.EffectiveProfile(e.Profile),
			ServiceID:    e.ServiceID,
			ServiceName:  e.ServiceName,
			TenantID:     e.TenantID,
			ProjectID:    e.ProjectID,
			Endpoint:     e.Endpoint,
			HasToken:     e.Token != "",
			ExpiresAt:    e.ExpiresAt.UTC().Format(time.RFC3339),
			Environments: e.Environments,
			Status:       credStatus(e, now),
		}
	}
	return json.NewEncoder(out).Encode(rows)
}

// credStatus returns ✗ no token / ✗ expired / ⚠ expiring / ✓ valid. An entry
// without a token is checked first: the SDK skips it whatever its expiry says.
func credStatus(e devcreds.Entry, now time.Time) string {
	expiresAt := e.ExpiresAt
	switch {
	case e.Token == "":
		return "✗ no token"
	case expiresAt.IsZero() || expiresAt.Before(now) || expiresAt.Equal(now):
		return "✗ expired"
	case expiresAt.Before(now.Add(30 * time.Minute)):
		return "⚠ expiring"
	default:
		return "✓ valid"
	}
}

// formatExpiry produces "in 6h 42m", "in 45s", or "expired".
func formatExpiry(expiresAt, now time.Time) string {
	if expiresAt.IsZero() || !expiresAt.After(now) {
		return "expired"
	}
	d := expiresAt.Sub(now).Truncate(time.Second)
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	s := int(d.Seconds()) % 60
	switch {
	case h > 0:
		return fmt.Sprintf("in %dh %dm", h, m)
	case m > 0:
		return fmt.Sprintf("in %dm %ds", m, s)
	default:
		return fmt.Sprintf("in %ds", s)
	}
}
