// Package wxfile parses and writes .wx files (hand-rolled recursive-descent).
package wxfile

import (
	"bufio"
	"fmt"
	"io"
	"strings"

	"github.com/westyxdev/nexus-cli/internal/conflict"
)

type ResourceType string

const (
	Secret ResourceType = "secret"
	Config ResourceType = "config"
	Flag   ResourceType = "flag"
)

type Workspace struct {
	Tenant  string
	Project string
}

type Defaults struct {
	OnConflict string
}

type Service struct {
	Name string
	ID   string
	Type string
}

type Resource struct {
	Kind       ResourceType
	Key        string
	Service    string
	Value      string
	OnConflict string
	NotSet     bool // a secret declared without a value; never written to the file
}

type File struct {
	Workspace Workspace
	Defaults  Defaults
	Services  []Service
	Resources []Resource
}

type blockKind int

const (
	blockNone blockKind = iota
	blockWorkspace
	blockDefaults
	blockService
	blockResource
)

// parseState carries the mutable state threaded through the line-by-line parse.
type parseState struct {
	f            File
	hasWorkspace bool
	block        blockKind
	service      *Service
	resource     *Resource
}

// Parse reads a .wx file from r and returns a populated File.
func Parse(r io.Reader) (File, error) {
	var ps parseState

	scanner := bufio.NewScanner(r)
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if err := ps.parseLine(line, lineNum); err != nil {
			return File{}, err
		}
	}

	if err := scanner.Err(); err != nil {
		return File{}, err
	}
	if ps.block != blockNone {
		return File{}, fmt.Errorf("wxfile: missing closing brace")
	}
	return ps.f, nil
}

// parseLine dispatches a single non-blank, non-comment line to the appropriate
// phase: opening a block, closing a block, or assigning a key/value.
func (ps *parseState) parseLine(line string, lineNum int) error {
	if ps.block == blockNone {
		return ps.parseOpenBlock(line, lineNum)
	}

	// Inside a block.
	if line == "}" {
		ps.parseCloseBlock()
		return nil
	}

	key, rawVal, ok := splitKV(line)
	if !ok {
		return nil
	}
	val, err := parseValue(rawVal)
	if err != nil {
		return fmt.Errorf("wxfile: line %d: %w", lineNum, err)
	}
	return ps.parseAssign(key, val, lineNum)
}

// parseOpenBlock parses a block header and opens the corresponding block.
func (ps *parseState) parseOpenBlock(line string, lineNum int) error {
	keyword, label, ok := parseBlockHeader(line)
	if !ok {
		return fmt.Errorf("wxfile: line %d: unexpected token: %q", lineNum, line)
	}
	switch keyword {
	case "workspace":
		if ps.hasWorkspace {
			return fmt.Errorf("wxfile: line %d: duplicate workspace block", lineNum)
		}
		ps.hasWorkspace = true
		ps.block = blockWorkspace
	case "defaults":
		ps.block = blockDefaults
	case "service":
		ps.service = &Service{Name: label}
		ps.block = blockService
	case "secret", "config", "flag":
		ps.resource = &Resource{Kind: ResourceType(keyword), Key: label}
		ps.block = blockResource
	default:
		return fmt.Errorf("wxfile: line %d: unknown block type %q", lineNum, keyword)
	}
	return nil
}

// parseCloseBlock finalises the current block and resets to the top level.
func (ps *parseState) parseCloseBlock() {
	switch ps.block {
	case blockService:
		ps.f.Services = append(ps.f.Services, *ps.service)
		ps.service = nil
	case blockResource:
		ps.f.Resources = append(ps.f.Resources, *ps.resource)
		ps.resource = nil
	}
	ps.block = blockNone
}

// parseAssign routes a key/value pair to the currently open block.
func (ps *parseState) parseAssign(key, val string, lineNum int) error {
	switch ps.block {
	case blockWorkspace:
		ps.parseWorkspaceField(key, val)
	case blockDefaults:
		return ps.parseDefaultsField(key, val, lineNum)
	case blockService:
		ps.parseServiceField(key, val)
	case blockResource:
		return ps.parseResourceField(key, val, lineNum)
	}
	return nil
}

// parseWorkspaceField assigns a field inside a workspace block.
func (ps *parseState) parseWorkspaceField(key, val string) {
	switch key {
	case "tenant":
		ps.f.Workspace.Tenant = val
	case "project":
		ps.f.Workspace.Project = val
	}
}

// parseDefaultsField assigns a field inside a defaults block.
func (ps *parseState) parseDefaultsField(key, val string, lineNum int) error {
	if key == "on_conflict" {
		if !conflict.IsValidPolicy(val) {
			return fmt.Errorf("wxfile: line %d: unknown on_conflict value %q (must be keep, overwrite, or ask)", lineNum, val)
		}
		ps.f.Defaults.OnConflict = val
	}
	return nil
}

// parseServiceField assigns a field inside a service block.
func (ps *parseState) parseServiceField(key, val string) {
	switch key {
	case "id":
		ps.service.ID = val
	case "type":
		ps.service.Type = val
	}
}

// parseResourceField assigns a field inside a resource block.
func (ps *parseState) parseResourceField(key, val string, lineNum int) error {
	switch key {
	case "service":
		ps.resource.Service = val
	case "value":
		ps.resource.Value = val
	case "on_conflict":
		if !conflict.IsValidPolicy(val) {
			return fmt.Errorf("wxfile: line %d: unknown on_conflict value %q (must be keep, overwrite, or ask)", lineNum, val)
		}
		ps.resource.OnConflict = val
	}
	return nil
}

// Write serialises f to w in canonical order: workspace, defaults, then each service
// block immediately followed by its resource blocks.
func Write(w io.Writer, f File) error {
	bw := bufio.NewWriter(w)

	if err := writeWorkspace(bw, f.Workspace); err != nil {
		return err
	}
	if f.Defaults.OnConflict != "" {
		if err := writeDefaults(bw, f.Defaults); err != nil {
			return err
		}
	}
	if err := writeServicesWithResources(bw, f); err != nil {
		return err
	}
	if err := writeOrphanResources(bw, f); err != nil {
		return err
	}
	return bw.Flush()
}

// writeServicesWithResources writes each service block immediately followed by
// its matching resource blocks, in canonical order.
func writeServicesWithResources(w io.Writer, f File) error {
	for _, svc := range f.Services {
		if err := writeService(w, svc); err != nil {
			return err
		}
		if err := writeServiceResources(w, f.Resources, svc.Name); err != nil {
			return err
		}
	}
	return nil
}

// writeServiceResources writes every resource whose Service matches serviceName.
func writeServiceResources(w io.Writer, resources []Resource, serviceName string) error {
	for _, res := range resources {
		if res.Service == serviceName {
			if err := writeResource(w, res); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeOrphanResources writes resources that reference no known service.
func writeOrphanResources(w io.Writer, f File) error {
	// Orphaned resources (no matching service)
	serviceNames := make(map[string]bool, len(f.Services))
	for _, s := range f.Services {
		serviceNames[s.Name] = true
	}
	for _, res := range f.Resources {
		if !serviceNames[res.Service] {
			if err := writeResource(w, res); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeWorkspace(w io.Writer, ws Workspace) error {
	fmt.Fprintln(w, "workspace {")
	if ws.Tenant != "" {
		fmt.Fprintf(w, "  tenant  = %q\n", ws.Tenant)
	}
	if ws.Project != "" {
		fmt.Fprintf(w, "  project = %q\n", ws.Project)
	}
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w)
	return nil
}

func writeDefaults(w io.Writer, d Defaults) error {
	fmt.Fprintln(w, "defaults {")
	if d.OnConflict != "" {
		fmt.Fprintf(w, "  on_conflict = %q\n", d.OnConflict)
	}
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w)
	return nil
}

func writeService(w io.Writer, s Service) error {
	fmt.Fprintf(w, "service %q {\n", s.Name)
	fmt.Fprintf(w, "  id   = %q\n", s.ID)
	fmt.Fprintf(w, "  type = %q\n", s.Type)
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w)
	return nil
}

func writeResource(w io.Writer, r Resource) error {
	fmt.Fprintf(w, "%s %q {\n", r.Kind, r.Key)
	if r.Service != "" {
		fmt.Fprintf(w, "  service     = %q\n", r.Service)
	}
	if r.Kind == Flag {
		fmt.Fprintf(w, "  value   = %s\n", r.Value)
	} else {
		fmt.Fprintf(w, "  value   = %q\n", r.Value)
	}
	if r.OnConflict != "" {
		fmt.Fprintf(w, "  on_conflict = %q\n", r.OnConflict)
	}
	fmt.Fprintln(w, "}")
	fmt.Fprintln(w)
	return nil
}

// ErrWorkspaceMismatch is returned by Merge when the existing file's workspace
// does not match the incoming service's context.
type ErrWorkspaceMismatch struct {
	FileTenant    string
	FileProject   string
	WantedTenant  string
	WantedProject string
}

func (e *ErrWorkspaceMismatch) Error() string {
	return fmt.Sprintf(
		"workspace mismatch: file bound to (%s/%s), requested (%s/%s).\n"+
			"  Remediation options:\n"+
			"  1. Delete the existing .wx file and re-run dev pull.\n"+
			"  2. Use --tenant and --project to match the file's workspace.",
		e.FileTenant, e.FileProject, e.WantedTenant, e.WantedProject,
	)
}

// Merge returns a new File with the target service's blocks replaced by the
// provided service and resources. Other services and their resources are
// preserved verbatim. Returns ErrWorkspaceMismatch if existing.Workspace does
// not match wantedWorkspace (both fields must match).
func Merge(existing File, wantedWorkspace Workspace, service Service, resources []Resource) (File, error) {
	if existing.Workspace.Tenant != wantedWorkspace.Tenant || existing.Workspace.Project != wantedWorkspace.Project {
		return File{}, &ErrWorkspaceMismatch{
			FileTenant:    existing.Workspace.Tenant,
			FileProject:   existing.Workspace.Project,
			WantedTenant:  wantedWorkspace.Tenant,
			WantedProject: wantedWorkspace.Project,
		}
	}

	var filteredServices []Service
	for _, s := range existing.Services {
		if s.Name != service.Name {
			filteredServices = append(filteredServices, s)
		}
	}
	var filteredResources []Resource
	for _, r := range existing.Resources {
		if r.Service != service.Name {
			filteredResources = append(filteredResources, r)
		}
	}
	filteredServices = append(filteredServices, service)
	filteredResources = append(filteredResources, resources...)

	return File{
		Workspace: existing.Workspace,
		Defaults:  existing.Defaults,
		Services:  filteredServices,
		Resources: filteredResources,
	}, nil
}

// parseBlockHeader parses `keyword {` or `keyword "label" {`.
func parseBlockHeader(line string) (keyword, label string, ok bool) {
	if !strings.HasSuffix(line, "{") {
		return "", "", false
	}
	inner := strings.TrimSpace(line[:len(line)-1])

	idx := strings.IndexByte(inner, ' ')
	if idx == -1 {
		return strings.TrimSpace(inner), "", true
	}
	keyword = inner[:idx]
	rest := strings.TrimSpace(inner[idx+1:])

	if strings.HasPrefix(rest, `"`) && strings.HasSuffix(rest, `"`) && len(rest) >= 2 {
		label = rest[1 : len(rest)-1]
		return keyword, label, true
	}
	// Label present but not properly quoted - still return keyword so we can give a better error.
	return keyword, "", true
}

// splitKV splits a line like `key = value` into key and raw value.
func splitKV(line string) (key, val string, ok bool) {
	// Strip inline comment
	if ci := strings.Index(line, " #"); ci >= 0 {
		line = line[:ci]
	}
	parts := strings.SplitN(line, "=", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), true
}

// parseValue parses a raw token: quoted string or bare true/false.
func parseValue(raw string) (string, error) {
	if strings.HasPrefix(raw, `"`) {
		if !strings.HasSuffix(raw, `"`) || len(raw) < 2 {
			return "", fmt.Errorf("unterminated string: %s", raw)
		}
		return raw[1 : len(raw)-1], nil
	}
	lower := strings.ToLower(raw)
	if lower == "true" || lower == "false" {
		return lower, nil
	}
	return "", fmt.Errorf("unquoted value %q - use double quotes for strings or true/false for booleans", raw)
}
