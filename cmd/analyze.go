package cmd

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/analyze"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/dotenv"
	"github.com/westyxdev/nexus-cli/internal/wxfile"
)

// AnalyzeOptions holds all inputs for RunAnalyze, separating them from cobra.
type AnalyzeOptions struct {
	InputPath  string
	OutputPath string
	Overwrite  bool
	Monorepo   bool
	Service    string

	// Tenant and Project fill the .wx workspace block, as dev pull fills it.
	Tenant, Project string
	// Target is the existing service --service resolved to; the values are
	// written against it instead of a template "default" service.
	Target *api.Service
}

var analyzeCmd = &cobra.Command{
	Use:   "analyze [path]",
	Short: "Analyze a .env file and write a .wx file",
	Args:  maxArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		inputPath := ".env"
		if len(args) == 1 {
			inputPath = args[0]
		}

		outputFlag, _ := cmd.Flags().GetString("output")
		overwrite, _ := cmd.Flags().GetBool("overwrite")
		monorepo, _ := cmd.Flags().GetBool("monorepo")
		multiService, _ := cmd.Flags().GetBool("multi-service")
		service, _ := cmd.Flags().GetString("service")

		cwd, _ := os.Getwd()

		opts := AnalyzeOptions{
			InputPath:  inputPath,
			OutputPath: resolveOutputPath(outputFlag, cwd),
			Overwrite:  overwrite,
			Monorepo:   monorepo || multiService,
			Service:    service,
		}
		if opts.Monorepo && service != "" {
			return clierror.ErrUsage("--service names one service; with --monorepo every prefix group becomes its own service")
		}
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		opts.Tenant, opts.Project = env.TenantID, env.ProjectID
		if service != "" {
			svc, err := env.Client.GetService(cmd.Context(), service, env.ProjectID, env.Environment)
			if err != nil {
				return err
			}
			opts.Target = &svc
		}
		return RunAnalyze(cmd.Context(), os.Stdout, opts)
	},
}

func init() {
	analyzeCmd.Flags().String("service", "", "Existing service ID or name")
	analyzeCmd.Flags().String("output", "", "Output path for .wx file")
	analyzeCmd.Flags().Bool("overwrite", false, "Replace existing output file")
	analyzeCmd.Flags().Bool("monorepo", false, "Enable multi-service mode")
	analyzeCmd.Flags().Bool("multi-service", false, "Enable multi-service mode (alias for --monorepo)")
	rootCmd.AddCommand(analyzeCmd)
}

// resolveOutputPath picks the .wx output path: an explicit --output flag wins;
// otherwise default under .westyx/ when that directory exists in cwd, else a
// bare .wx in cwd. Pure but for the cwd stat, so it is unit-testable.
func resolveOutputPath(outputFlag, cwd string) string {
	if outputFlag != "" {
		return outputFlag
	}
	if _, err := os.Stat(filepath.Join(cwd, westyxDir)); err == nil {
		return defaultWxPath(cwd)
	}
	return filepath.Join(cwd, ".wx")
}

// RunAnalyze is the testable entry point for westyx analyze.
func RunAnalyze(_ context.Context, out io.Writer, opts AnalyzeOptions) (err error) {
	// Collision guard.
	isFirstWrite := true
	if _, err := os.Stat(opts.OutputPath); err == nil {
		isFirstWrite = false
		if !opts.Overwrite {
			return fmt.Errorf("output file %q already exists - pass --overwrite to replace it", opts.OutputPath)
		}
	}

	// Parse .env.
	envFile, err := os.Open(opts.InputPath)
	if err != nil {
		return fmt.Errorf("open %q: %w", opts.InputPath, err)
	}
	defer envFile.Close() //nolint:errcheck

	entries, err := dotenv.Parse(envFile)
	if err != nil {
		return fmt.Errorf("parse %q: %w", opts.InputPath, err)
	}

	entries = withoutConnectionSettings(out, entries)

	// Build wxfile.File.
	f := buildWxFile(entries, opts.Monorepo)
	f.Workspace = wxfile.Workspace{Tenant: opts.Tenant, Project: opts.Project}
	if opts.Target != nil && !opts.Monorepo {
		bindToService(&f, *opts.Target)
	}

	// Write output.
	outFile, err := os.Create(opts.OutputPath)
	if err != nil {
		return fmt.Errorf("create %q: %w", opts.OutputPath, err)
	}
	defer func() {
		if cerr := outFile.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()

	if err := writeAnalyzeOutput(outFile, f); err != nil {
		return err
	}

	// Auto-gitignore on first write.
	if isFirstWrite {
		if err := ensureGitignore(opts.OutputPath); err != nil {
			return err
		}
	}

	return nil
}

func buildWxFile(entries []dotenv.Entry, monorepo bool) wxfile.File {
	var f wxfile.File

	if monorepo {
		groups, singles := analyze.GroupByPrefix(entries)

		for _, g := range groups {
			svc := wxfile.Service{Name: g.Name, ID: "", Type: "backend"}
			f.Services = append(f.Services, svc)
			for _, e := range g.Entries {
				f.Resources = append(f.Resources, classifyEntry(e, g.Name))
			}
		}

		if len(singles) > 0 {
			const sharedName = "shared"
			f.Services = append(f.Services, wxfile.Service{Name: sharedName, ID: "", Type: "umbrella"})
			for _, e := range singles {
				f.Resources = append(f.Resources, classifyEntry(e, sharedName))
			}
		}
	} else {
		const svcName = "default"
		f.Services = append(f.Services, wxfile.Service{Name: svcName, ID: "", Type: "backend"})
		for _, e := range entries {
			f.Resources = append(f.Resources, classifyEntry(e, svcName))
		}
	}

	// Emit template comment on all services with empty ID.
	// The comment goes into the file as a standalone comment block via the Write path.
	// Since wxfile.Write doesn't support comments, we inject it via the service name in a
	// wrapper not visible to the struct - instead we add it as a custom writer step.
	// For now, the template service block is signalled by empty ID and type.
	// The actual "Fill in..." comment is written by a dedicated helper below.
	return f
}

func classifyEntry(e dotenv.Entry, svcName string) wxfile.Resource {
	kind := analyze.Classify(e.Key, e.Value)
	var resKind wxfile.ResourceType
	switch kind {
	case analyze.TypeSecret:
		resKind = wxfile.Secret
	case analyze.TypeFlag:
		resKind = wxfile.Flag
	default:
		resKind = wxfile.Config
	}
	return wxfile.Resource{
		Kind:    resKind,
		Key:     e.Key,
		Service: svcName,
		Value:   e.Value,
	}
}

// writeAnalyzeOutput writes f using wxfile.Write but prepends a template comment
// before each service block that has an empty ID.
func writeAnalyzeOutput(w io.Writer, f wxfile.File) error {
	hasTemplateService := false
	for _, svc := range f.Services {
		if svc.ID == "" {
			hasTemplateService = true
			break
		}
	}
	if hasTemplateService {
		fmt.Fprintln(w, "# Fill in to create a new service, or re-run with --service=<id|name>")
	}
	return wxfile.Write(w, f)
}

// ensureGitignore finds the nearest .gitignore walking up from outputPath and
// appends *.wx and !.westyx/example.wx. Creates one in the output file's directory if absent.
func ensureGitignore(outputPath string) (err error) {
	outputDir := filepath.Dir(outputPath)
	giPath := findGitignore(outputDir)
	if giPath == "" {
		giPath = filepath.Join(outputDir, ".gitignore")
	}

	existing, _ := os.ReadFile(giPath)
	if strings.Contains(string(existing), "*.wx") {
		return nil
	}

	f, err := os.OpenFile(giPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return fmt.Errorf("open .gitignore: %w", err)
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()

	w := bufio.NewWriter(f)
	fmt.Fprintln(w, "*.wx")
	fmt.Fprintln(w, "!.westyx/example.wx")
	return w.Flush()
}

func findGitignore(start string) string {
	dir := start
	for {
		candidate := filepath.Join(dir, ".gitignore")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

// withoutConnectionSettings drops WESTYX_* entries: they are how an application
// reaches Nexus - an endpoint, a key - not values to store in it. Imported, a
// key would sit inside the service it unlocks, and WESTYX_SERVICE_ENDPOINT is
// what dev run supplies. Each dropped key is named, so nothing vanishes
// silently.
func withoutConnectionSettings(out io.Writer, entries []dotenv.Entry) []dotenv.Entry {
	kept := entries[:0:0]
	for _, e := range entries {
		if strings.HasPrefix(strings.ToUpper(e.Key), "WESTYX_") {
			fmt.Fprintf(out, "skipped %s - a Nexus connection setting, not a value; with Developer WIF and 'westyx dev run' it is no longer needed in .env\n", e.Key)
			continue
		}
		kept = append(kept, e)
	}
	return kept
}

// bindToService writes a single-service file against an existing service
// instead of the "default" template, so the file can be pushed without editing.
func bindToService(f *wxfile.File, svc api.Service) {
	f.Services = []wxfile.Service{{Name: svc.Name, ID: svc.ID, Type: string(svc.Kind)}}
	for i := range f.Resources {
		f.Resources[i].Service = svc.Name
	}
}
