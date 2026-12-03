// Package projectconfig parses and writes the .westyx/config file.
package projectconfig

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Script is an entry from a script "name" {} block in .westyx/config.
type Script struct {
	Command string // required
	Profile string // optional; empty means default .wx
	Service string // optional; id or name of the service the command runs as
}

// Config holds the parsed fields from a .westyx/config file.
type Config struct {
	Tenant      string // an id; a name is accepted on read and resolved by the caller
	Project     string // likewise
	Environment string
	Service     string // optional default service for ad-hoc dev run / dev setup

	// TenantName and ProjectName are the comment above the workspace block, so a
	// person can read which ids they are. Read back for display only, never to
	// resolve an id. Left empty on a rewrite, the existing comment is kept.
	TenantName  string
	ProjectName string

	DefaultScript string            // from run { default_script = "..." }
	Scripts       map[string]Script // keyed by script name
	HasRunBlock   bool              // true if a run {} block was present
}

type blockKind int

const (
	blockNone blockKind = iota
	blockWorkspace
	blockRun
	blockScript
	blockUnknown
)

// Parse reads a .westyx/config file and returns the populated Config.
// Returns an empty Config (no error) if blocks are absent.
// Returns an error on I/O failure or scanner error.
func Parse(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, err
	}
	defer f.Close() //nolint:errcheck

	var cfg Config
	var curBlock blockKind
	var curScriptName string
	var curScript Script

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			readNameComment(&cfg, line)
			continue
		}

		if curBlock == blockNone {
			curBlock, curScriptName, curScript = openBlock(&cfg, line, curScriptName, curScript)
			continue
		}

		if line == "}" {
			closeBlock(&cfg, curBlock, curScriptName, curScript)
			curBlock = blockNone
			continue
		}

		key, val, ok := parseKV(line)
		if !ok {
			continue
		}

		applyKV(&cfg, &curScript, curBlock, key, val)
	}
	return cfg, scanner.Err()
}

// openBlock interprets a block-header line encountered outside any block and returns
// the resulting block state. The current script name and script are passed through
// and returned unchanged, except when a script block opens, in which case they are
// reset to the new name and an empty Script.
func openBlock(cfg *Config, line, curScriptName string, curScript Script) (blockKind, string, Script) {
	keyword, label, ok := parseBlockHeader(line)
	if !ok {
		return blockNone, curScriptName, curScript
	}
	switch keyword {
	case "workspace":
		return blockWorkspace, curScriptName, curScript
	case "run":
		cfg.HasRunBlock = true
		return blockRun, curScriptName, curScript
	case "script":
		return blockScript, label, Script{}
	default:
		return blockUnknown, curScriptName, curScript
	}
}

// closeBlock commits the just-closed block. Only a script block has a side effect:
// the accumulated script is stored under its name.
func closeBlock(cfg *Config, curBlock blockKind, curScriptName string, curScript Script) {
	if curBlock == blockScript {
		if cfg.Scripts == nil {
			cfg.Scripts = make(map[string]Script)
		}
		cfg.Scripts[curScriptName] = curScript
	}
}

// applyKV assigns a key/value pair to the field selected by the current block.
func applyKV(cfg *Config, curScript *Script, curBlock blockKind, key, val string) {
	switch curBlock {
	case blockWorkspace:
		switch key {
		case "tenant":
			cfg.Tenant = val
		case "project":
			cfg.Project = val
		case "environment":
			cfg.Environment = val
		case "service":
			cfg.Service = val
		}
	case blockRun:
		if key == "default_script" {
			cfg.DefaultScript = val
		}
	case blockScript:
		switch key {
		case "command":
			curScript.Command = val
		case "profile":
			curScript.Profile = val
		case "service":
			curScript.Service = val
		}
	}
}

// Write replaces the workspace block in path with cfg.
// All content outside the workspace block (run, script blocks, comments) is preserved.
// Fields are only written if non-empty. The workspace block must already exist in the
// file; Write returns an error if it is absent rather than creating one from scratch.
// Uses an atomic write (temp file + rename).
func Write(path string, cfg Config) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	lines := strings.Split(string(content), "\n")
	start, end := -1, -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == workspaceHeader {
			start = i
			continue
		}
		if start >= 0 && end < 0 && trimmed == "}" {
			end = i
			break
		}
	}
	if start < 0 || end < 0 {
		return fmt.Errorf("projectconfig: no workspace block found in %s", path)
	}

	block, err := renderWorkspace(cfg)
	if err != nil {
		return err
	}
	if c := nameComment(cfg); c != "" {
		if start > 0 && isNameComment(lines[start-1]) {
			start--
		}
		block = append([]string{c}, block...)
	}

	out := make([]string, 0, len(lines))
	out = append(out, lines[:start]...)
	out = append(out, block...)
	out = append(out, lines[end+1:]...)

	return writeAtomic(path, []byte(strings.Join(out, "\n")))
}

// Ensure makes path hold a workspace block for cfg. A missing file is created,
// directory included, with cfg's run and script blocks too; an existing file
// keeps everything outside its workspace block, and one without a workspace
// block gains it at the top.
func Ensure(path string, cfg Config) error {
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		rendered, rerr := Render(cfg)
		if rerr != nil {
			return rerr
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return writeAtomic(path, []byte(rendered))
	}
	if err != nil {
		return err
	}
	if hasWorkspaceBlock(content) {
		return Write(path, cfg)
	}
	block, err := renderWorkspace(cfg)
	if err != nil {
		return err
	}
	if c := nameComment(cfg); c != "" {
		block = append([]string{c}, block...)
	}
	return writeAtomic(path, []byte(strings.Join(block, "\n")+"\n\n"+string(content)))
}

// AddScript appends a script block named name unless one exists, and with makeDefault a run block
// naming it when the file has none. Everything already in the file is kept as it is.
func AddScript(path, name string, sc Script, makeDefault bool) (bool, error) {
	cfg, err := Parse(path)
	if err != nil {
		return false, err
	}
	if _, exists := cfg.Scripts[name]; exists {
		return false, nil
	}
	lines, err := renderScript(name, sc)
	if err != nil {
		return false, err
	}
	if makeDefault && !cfg.HasRunBlock {
		v, err := quote(name)
		if err != nil {
			return false, err
		}
		lines = append([]string{"run {", "  default_script = " + v, "}", ""}, lines...)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	text := strings.TrimRight(string(content), "\n") + "\n\n" + strings.Join(lines, "\n") + "\n"
	return true, writeAtomic(path, []byte(text))
}

// Render produces a complete .westyx/config for cfg, in the form Parse reads
// back: workspace, then run, then scripts in name order.
func Render(cfg Config) (string, error) {
	lines, err := renderWorkspace(cfg)
	if err != nil {
		return "", err
	}
	if c := nameComment(cfg); c != "" {
		lines = append([]string{c}, lines...)
	}
	if cfg.DefaultScript != "" {
		v, err := quote(cfg.DefaultScript)
		if err != nil {
			return "", err
		}
		lines = append(lines, "", "run {", "  default_script = "+v, "}")
	}
	names := make([]string, 0, len(cfg.Scripts))
	for name := range cfg.Scripts {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		block, err := renderScript(name, cfg.Scripts[name])
		if err != nil {
			return "", err
		}
		lines = append(lines, "")
		lines = append(lines, block...)
	}
	return strings.Join(lines, "\n") + "\n", nil
}

func renderScript(name string, sc Script) ([]string, error) {
	label, err := quote(name)
	if err != nil {
		return nil, err
	}
	lines := []string{"script " + label + " {"}
	for _, kv := range [][2]string{{"command", sc.Command}, {"profile", sc.Profile}, {"service", sc.Service}} {
		if kv[1] == "" {
			continue
		}
		v, err := quote(kv[1])
		if err != nil {
			return nil, err
		}
		lines = append(lines, "  "+kv[0]+" = "+v)
	}
	return append(lines, "}"), nil
}

func renderWorkspace(cfg Config) ([]string, error) {
	block := []string{workspaceHeader}
	for _, kv := range [][2]string{
		{"tenant ", cfg.Tenant},
		{"project", cfg.Project},
		{"environment", cfg.Environment},
		{"service", cfg.Service},
	} {
		if kv[1] == "" {
			continue
		}
		v, err := quote(kv[1])
		if err != nil {
			return nil, err
		}
		block = append(block, "  "+kv[0]+" = "+v)
	}
	return append(block, "}"), nil
}

// quote renders a value the way parseKV reads it back: one pair of quotes, no
// escaping. The format is line based, so a line break cannot be represented.
func quote(v string) (string, error) {
	if strings.ContainsAny(v, "\r\n") {
		return "", fmt.Errorf("projectconfig: a value cannot contain a line break: %q", v)
	}
	return `"` + v + `"`, nil
}

const nameCommentPrefix = "# workspace: "

// The labels of the two names inside a nameComment.
const (
	tenantNameLabel  = "tenant "
	projectNameLabel = "project "
)

// workspaceHeader opens the workspace block.
const workspaceHeader = "workspace {"

// nameComment renders the human-readable names of the workspace ids, or "".
func nameComment(cfg Config) string {
	var parts []string
	if cfg.TenantName != "" {
		parts = append(parts, tenantNameLabel+cfg.TenantName)
	}
	if cfg.ProjectName != "" {
		parts = append(parts, projectNameLabel+cfg.ProjectName)
	}
	if len(parts) == 0 {
		return ""
	}
	return nameCommentPrefix + strings.Join(parts, ", ")
}

// readNameComment fills the display names from a nameComment line; any other line is ignored.
func readNameComment(cfg *Config, line string) {
	rest, ok := strings.CutPrefix(line, nameCommentPrefix)
	if !ok {
		return
	}
	if project, ok := strings.CutPrefix(rest, projectNameLabel); ok {
		cfg.ProjectName = project
		return
	}
	tenant, ok := strings.CutPrefix(rest, tenantNameLabel)
	if !ok {
		return
	}
	cfg.TenantName, cfg.ProjectName, _ = strings.Cut(tenant, ", "+projectNameLabel)
}

func isNameComment(line string) bool {
	return strings.HasPrefix(strings.TrimSpace(line), nameCommentPrefix)
}

func hasWorkspaceBlock(content []byte) bool {
	for _, line := range strings.Split(string(content), "\n") {
		if strings.TrimSpace(line) == workspaceHeader {
			return true
		}
	}
	return false
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".westyx-config-*.tmp")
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
	if err := os.Chmod(tmpPath, 0644); err != nil {
		os.Remove(tmpPath) //nolint:errcheck
		return err
	}
	return os.Rename(tmpPath, path)
}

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
	}
	return keyword, label, true
}

func parseKV(line string) (key, value string, ok bool) {
	parts := strings.SplitN(line, "=", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	key = strings.TrimSpace(parts[0])
	value = strings.TrimSpace(parts[1])
	// Exactly one pair: an inner quote belongs to the value, and a command
	// quoting its own arguments is common.
	if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
		value = value[1 : len(value)-1]
	}
	return key, value, true
}
