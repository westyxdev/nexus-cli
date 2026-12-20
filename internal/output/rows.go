package output

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/westyxdev/nexus-cli/internal/api"
)

// TenantRow adapts api.Tenant to the Row interface for table/plain output.
// The anonymous embedding preserves api.Tenant's JSON shape so JSON output
// is byte-identical to encoding the underlying slice.
type TenantRow struct {
	api.Tenant
}

func (r TenantRow) RowID() string { return r.ID }
func (r TenantRow) Plain() string { return r.Name }
func (r TenantRow) Cells(active bool) []string {
	marker := ""
	if active {
		marker = "*"
	}
	return []string{r.ID, r.Name, r.Role, marker}
}

// ProjectRow adapts api.Project to the Row interface.
type ProjectRow struct {
	api.Project
}

func (r ProjectRow) RowID() string { return r.ID }
func (r ProjectRow) Plain() string { return r.Name }
func (r ProjectRow) Cells(active bool) []string {
	marker := ""
	if active {
		marker = "*"
	}
	return []string{r.ID, r.Name, r.Tier, marker}
}

// NotSet is shown for a secret that is declared and has no value.
const NotSet = "(not set)"

// ResourceRow adapts api.Resource to the Row interface for list output.
// ServiceName drives the SERVICE column; Environment (promoted from the
// embedded Resource, set by the caller from the resolved service before
// wrapping) drives the ENVIRONMENT column and the JSON "environment" key -
// disambiguates same-named services across environments. Masked redacts the
// value in table output (secrets only) and is excluded from JSON, which
// otherwise keeps the api.Resource shape (kind, key, value, service_id,
// environment).
type ResourceRow struct {
	api.Resource
	ServiceName string `json:"-"`
	Masked      bool   `json:"-"`
}

func (r ResourceRow) RowID() string { return r.Key }
func (r ResourceRow) Plain() string { return r.Key + "=" + r.Value }
func (r ResourceRow) Cells(_ bool) []string {
	value := r.Value
	switch {
	case r.NotSet:
		value = NotSet
	case r.Masked:
		value = Mask
	}
	return []string{r.ServiceName, r.Environment, r.Key, value}
}

// SnapshotRow adapts api.Snapshot to the Row interface for list output.
type SnapshotRow struct {
	api.Snapshot
}

func (r SnapshotRow) RowID() string { return r.ID }
func (r SnapshotRow) Plain() string { return r.ID }
func (r SnapshotRow) Cells(_ bool) []string {
	name := r.Name
	if name == "" {
		name = "-"
	}
	return []string{
		r.ID, name, r.Env,
		FormatSnapshotCreated(r.CreatedAt),
		AutoDeleteLabel(r.AutoDeleteAt),
		strconv.Itoa(r.ServiceCount),
	}
}

// WrapSnapshots wraps a slice of api.Snapshot into Row-implementing view rows.
func WrapSnapshots(ss []api.Snapshot) []SnapshotRow {
	rows := make([]SnapshotRow, len(ss))
	for i, s := range ss {
		rows[i] = SnapshotRow{Snapshot: s}
	}
	return rows
}

// FormatSnapshotCreated renders a snapshot's creation time for display:
// local time zone, minute precision.
func FormatSnapshotCreated(t time.Time) string {
	return t.Local().Format("2006-01-02 15:04")
}

// AutoDeleteLabel renders a snapshot's auto-delete state: "keep" when pinned
// (at == nil), "due" once the deadline has passed (cleanup pending),
// otherwise "in N days" rounded to the nearest day (minimum 1).
func AutoDeleteLabel(at *time.Time) string {
	if at == nil {
		return "keep"
	}
	d := time.Until(*at)
	if d <= 0 {
		return "due"
	}
	days := int(math.Round(d.Hours() / 24))
	if days < 1 {
		days = 1
	}
	return fmt.Sprintf("in %d days", days)
}

// ServiceRow adapts api.Service to the Row interface for list and get output
// (table/plain; `service get -f json` encodes the single api.Service object directly).
type ServiceRow struct {
	api.Service
}

func (r ServiceRow) RowID() string { return r.ID }
func (r ServiceRow) Plain() string { return r.Name }
func (r ServiceRow) Cells(_ bool) []string {
	endpoint := r.Endpoint
	if endpoint == "" {
		endpoint = "-"
	}
	umbrella := "-"
	if r.IsUmbrella {
		umbrella = "✓"
	}
	return []string{r.ID, r.Name, r.Kind, r.Env, endpoint, umbrella}
}

// WrapServices wraps a slice of api.Service into Row-implementing view rows.
func WrapServices(ss []api.Service) []ServiceRow {
	rows := make([]ServiceRow, len(ss))
	for i, s := range ss {
		rows[i] = ServiceRow{Service: s}
	}
	return rows
}

// EnvironmentRow adapts one allowed environment name to the Row interface.
// Tier is denormalized onto every row (same value throughout) so json/plain
// output carries it - the table view shows it once instead, as a preface
// line above the header, since repeating an identical value per row there
// would just be noise.
type EnvironmentRow struct {
	Name string `json:"name"`
	Tier string `json:"tier"`
}

func (r EnvironmentRow) RowID() string { return r.Name }
func (r EnvironmentRow) Plain() string { return r.Name }
func (r EnvironmentRow) Cells(active bool) []string {
	marker := ""
	if active {
		marker = "*"
	}
	return []string{r.Name, marker}
}

// WrapEnvironments wraps a project's allowed environment names into
// Row-implementing view rows, denormalizing tier onto each one.
func WrapEnvironments(tier string, names []string) []EnvironmentRow {
	rows := make([]EnvironmentRow, len(names))
	for i, n := range names {
		rows[i] = EnvironmentRow{Name: n, Tier: tier}
	}
	return rows
}

// ProjectEnvironmentRow adapts one project-scoped api.ProjectEnvironment to
// the Row interface. Name (equal to Slug) and Tier are denormalized onto each
// row so existing JSON consumers reading name/tier stay compatible.
type ProjectEnvironmentRow struct {
	Name        string `json:"name"`
	Tier        string `json:"tier"`
	Slug        string `json:"slug"`
	DisplayName string `json:"display_name,omitempty"`
	EnvClass    string `json:"env_class,omitempty"`
	Sensitivity string `json:"sensitivity,omitempty"`
	Level       int    `json:"level,omitempty"`
	Enabled     bool   `json:"enabled"`
}

// SanitizeText strips control characters (including ANSI escapes) from server-provided text before printing to a terminal.
func SanitizeText(s string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return strings.TrimSpace(cleaned)
}

func sanitizeTableCell(s string) string {
	cleaned := SanitizeText(s)
	if cleaned == "" {
		return "-"
	}
	return cleaned
}

func (r ProjectEnvironmentRow) RowID() string { return r.Slug }
func (r ProjectEnvironmentRow) Plain() string { return r.Slug }
func (r ProjectEnvironmentRow) Cells(active bool) []string {
	marker := ""
	if active {
		marker = "*"
	}
	level := "-"
	if r.Level > 0 {
		level = strconv.Itoa(r.Level)
	}
	class := "-"
	if r.EnvClass != "" {
		class = r.EnvClass
	}
	return []string{r.Slug, sanitizeTableCell(r.DisplayName), level, class, marker}
}

// WrapProjectEnvironments wraps enabled project-scoped environments and any
// extra allowed slugs (such as the caller's personal environment) into
// Row-implementing view rows, denormalizing tier onto each one.
func WrapProjectEnvironments(tier string, envs []api.ProjectEnvironment, allowed []string) []ProjectEnvironmentRow {
	seen := make(map[string]struct{}, len(envs))
	rows := make([]ProjectEnvironmentRow, 0, len(envs)+1)
	for _, e := range envs {
		seen[e.Slug] = struct{}{}
		if !e.Enabled {
			continue
		}
		rows = append(rows, ProjectEnvironmentRow{
			Name:        e.Slug,
			Tier:        tier,
			Slug:        e.Slug,
			DisplayName: e.DisplayName,
			EnvClass:    e.EnvClass,
			Sensitivity: e.Sensitivity,
			Level:       e.Level,
			Enabled:     e.Enabled,
		})
	}
	for _, slug := range allowed {
		if _, ok := seen[slug]; ok {
			continue
		}
		rows = append(rows, ProjectEnvironmentRow{
			Name:    slug,
			Tier:    tier,
			Slug:    slug,
			Enabled: true,
		})
	}
	return rows
}

// WrapTenants wraps a slice of api.Tenant into Row-implementing view rows.
func WrapTenants(ts []api.Tenant) []TenantRow {
	rows := make([]TenantRow, len(ts))
	for i, t := range ts {
		rows[i] = TenantRow{Tenant: t}
	}
	return rows
}

// WrapProjects wraps a slice of api.Project into Row-implementing view rows.
func WrapProjects(ps []api.Project) []ProjectRow {
	rows := make([]ProjectRow, len(ps))
	for i, p := range ps {
		rows[i] = ProjectRow{Project: p}
	}
	return rows
}

// TrustPolicyRow adapts api.TrustPolicy to the Row interface for table/plain output.
type TrustPolicyRow struct {
	api.TrustPolicy
}

func (r TrustPolicyRow) RowID() string { return r.ID }
func (r TrustPolicyRow) Plain() string { return r.ID }
func (r TrustPolicyRow) Cells(_ bool) []string {
	return []string{
		sanitizeTableCell(r.ID),
		sanitizeTableCell(r.Provider),
		sanitizeTableCell(r.Subject),
		sanitizeTableCell(r.IssuerURL),
		sanitizeTableCell(r.Audience),
		sanitizeTableCell(r.JWKSMode()),
		sanitizeTableCell(r.Description),
	}
}

// WrapTrustPolicies wraps a slice of api.TrustPolicy into Row-implementing view rows.
func WrapTrustPolicies(ps []api.TrustPolicy) []TrustPolicyRow {
	rows := make([]TrustPolicyRow, len(ps))
	for i, p := range ps {
		rows[i] = TrustPolicyRow{TrustPolicy: p}
	}
	return rows
}

// UmbrellaRow adapts a linked umbrella api.Service for `service umbrella list`.
type UmbrellaRow struct {
	api.Service
}

func (r UmbrellaRow) RowID() string { return r.ID }
func (r UmbrellaRow) Plain() string {
	if r.Name != "" {
		return r.Name
	}
	return r.ID
}
func (r UmbrellaRow) Cells(_ bool) []string {
	return []string{r.ID, sanitizeTableCell(r.Name), sanitizeTableCell(r.Kind), sanitizeTableCell(r.Env)}
}

// WrapUmbrellas wraps linked umbrella services into Row-implementing view rows.
func WrapUmbrellas(ss []api.Service) []UmbrellaRow {
	rows := make([]UmbrellaRow, len(ss))
	for i, s := range ss {
		rows[i] = UmbrellaRow{Service: s}
	}
	return rows
}

// APIKeyRow adapts api.APIKey to the Row interface for table/plain/json output.
type APIKeyRow struct {
	api.APIKey
	ServiceName string `json:"-"`
}

func (r APIKeyRow) RowID() string { return r.ID }
func (r APIKeyRow) Plain() string { return r.ID }
func (r APIKeyRow) Cells(_ bool) []string {
	target := "-"
	switch r.Scope {
	case "service":
		if r.ServiceName != "" {
			target = r.ServiceName
		} else if r.ServiceID != "" {
			target = r.ServiceID
		}
	case "env":
		if r.Env != nil && *r.Env != "" {
			target = *r.Env
		} else if r.DevEnvID != nil && *r.DevEnvID != "" {
			target = "dev:" + *r.DevEnvID
		}
	}
	expires := "never"
	if r.ExpiresAt != nil {
		expires = FormatSnapshotCreated(*r.ExpiresAt)
	}
	return []string{
		r.ID,
		sanitizeTableCell(r.Name),
		sanitizeTableCell(r.KeyPrefix),
		sanitizeTableCell(r.Capability),
		sanitizeTableCell(r.Scope),
		sanitizeTableCell(r.KeyScope),
		sanitizeTableCell(target),
		expires,
	}
}

// WrapAPIKeys wraps api.APIKey items into Row-implementing view rows.
func WrapAPIKeys(keys []api.APIKey, serviceNames map[string]string) []APIKeyRow {
	rows := make([]APIKeyRow, len(keys))
	for i, k := range keys {
		rows[i] = APIKeyRow{
			APIKey:      k,
			ServiceName: serviceNames[k.ServiceID],
		}
	}
	return rows
}
