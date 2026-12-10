package cmd

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/clierror"
)

const maxSecretFileBytes = 1 << 20 // 1 MiB

var secretCmd = &cobra.Command{
	Use:   "secret",
	Short: "Manage secrets",
}

var secretGetCmd = &cobra.Command{
	Use:   "get <key>",
	Short: "Get a secret value",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, apiClient, _, err := resolveResourceClient(cmd)
		if err != nil {
			return err
		}
		service, _ := cmd.Flags().GetString("service")
		noticeIfDefaultEnvironmentForArg(env, service)
		return RunResourceGet(cmd.Context(), env, apiClient, secretKind, args[0], service, env.Environment)
	},
}

var secretSetCmd = &cobra.Command{
	Use:   "set <key> [value]",
	Short: "Set a secret value (pass <value>, '-' for stdin, or --from-file <path>)",
	// Custom flag parsing keeps PEM values ("-----BEGIN...") from tripping pflag without requiring "--".
	DisableFlagParsing: true,
	RunE: func(cmd *cobra.Command, rawArgs []string) error {
		posArgs, showHelp, err := parseSecretSetFlags(cmd, rawArgs)
		if err != nil {
			return err
		}
		if showHelp {
			return cmd.Help()
		}

		fromFile, _ := cmd.Flags().GetString("from-file")
		secretType, _ := cmd.Flags().GetString("type")
		typeExplicit := cmd.Flags().Changed("type")
		service, _ := cmd.Flags().GetString("service")

		setArgs, err := buildSecretSetArgs(posArgs, fromFile, secretType, typeExplicit, service, cmd.InOrStdin())
		if err != nil {
			return err
		}

		env, apiClient, _, err := resolveResourceClient(cmd)
		if err != nil {
			return err
		}
		setArgs.Environment = env.Environment
		noticeIfDefaultEnvironmentForArg(env, service)
		return RunResourceSet(cmd.Context(), env, apiClient, secretKind, setArgs)
	},
}

// parseSecretSetFlags separates PEM-style ("---...") positional values from real CLI flags before delegating to pflag.
func parseSecretSetFlags(cmd *cobra.Command, rawArgs []string) ([]string, bool, error) {
	flagArgs := make([]string, 0, len(rawArgs))
	var pemArgs []string
	afterDoubleDash := false

	for _, arg := range rawArgs {
		if afterDoubleDash {
			flagArgs = append(flagArgs, arg)
			continue
		}
		if arg == "--" {
			afterDoubleDash = true
			flagArgs = append(flagArgs, arg)
			continue
		}
		if arg == "-h" || arg == "--help" {
			return nil, true, nil
		}
		if strings.HasPrefix(arg, "---") {
			pemArgs = append(pemArgs, arg)
			continue
		}
		flagArgs = append(flagArgs, arg)
	}

	if err := cmd.Flags().Parse(flagArgs); err != nil {
		return nil, false, clierror.ErrInvocation(err.Error())
	}
	posArgs := append([]string{}, cmd.Flags().Args()...)
	posArgs = append(posArgs, pemArgs...)
	return posArgs, false, nil
}

func buildSecretSetArgs(
	posArgs []string,
	fromFile string,
	secretType string,
	typeExplicit bool,
	service string,
	stdin io.Reader,
) (ResourceSetArgs, error) {
	if len(posArgs) == 0 {
		return ResourceSetArgs{}, clierror.ErrInvocation("accepts 1 or 2 arg(s), received 0: <key> [value]")
	}
	if len(posArgs) > 2 {
		return ResourceSetArgs{}, clierror.ErrInvocation(fmt.Sprintf("accepts at most 2 arg(s), received %d", len(posArgs)))
	}
	key := posArgs[0]
	hasValueArg := len(posArgs) == 2
	var valueArg string
	if hasValueArg {
		valueArg = posArgs[1]
	}

	value, metadata, defaultedToFile, err := resolveSecretSetValue(fromFile, valueArg, hasValueArg, stdin)
	if err != nil {
		return ResourceSetArgs{}, err
	}
	if !typeExplicit && defaultedToFile {
		secretType = "file"
	}

	return ResourceSetArgs{
		Key:            key,
		Value:          value,
		Service:        service,
		SecretType:     secretType,
		SecretMetadata: metadata,
	}, nil
}

func resolveSecretSetValue(fromFile, valueArg string, hasValueArg bool, stdin io.Reader) (string, map[string]any, bool, error) {
	if fromFile != "" && hasValueArg {
		return "", nil, false, clierror.ErrInvocation("cannot pass both a positional value and --from-file")
	}
	if fromFile == "" && !hasValueArg {
		return "", nil, false, clierror.ErrInvocation("missing secret value: pass <value>, '-' for stdin, or --from-file <path>")
	}

	if fromFile != "" {
		raw, filename, err := readSecretSource(fromFile, stdin)
		if err != nil {
			return "", nil, false, err
		}
		val, enc := encodeSecretPayload(raw)
		meta := map[string]any{"encoding": enc}
		if filename != "" {
			meta["filename"] = filename
		}
		return val, meta, true, nil
	}

	if valueArg == "-" {
		raw, err := readLimited(stdin, "stdin")
		if err != nil {
			return "", nil, false, err
		}
		val, enc := encodeSecretPayload(raw)
		var meta map[string]any
		if enc == "base64" {
			meta = map[string]any{"encoding": enc}
		}
		return val, meta, false, nil
	}

	return valueArg, nil, false, nil
}

func readSecretSource(fromFile string, stdin io.Reader) ([]byte, string, error) {
	if fromFile == "-" {
		raw, err := readLimited(stdin, "stdin")
		return raw, "", err
	}
	f, err := os.Open(fromFile)
	if err != nil {
		return nil, "", fmt.Errorf("read --from-file %q: %w", fromFile, err)
	}
	defer func() { _ = f.Close() }()

	raw, err := readLimited(f, fromFile)
	if err != nil {
		return nil, "", err
	}
	return raw, filepath.Base(fromFile), nil
}

func readLimited(r io.Reader, label string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxSecretFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", label, err)
	}
	if len(data) > maxSecretFileBytes {
		return nil, clierror.ErrUsage(fmt.Sprintf("%s exceeds maximum secret size of %d bytes", label, maxSecretFileBytes))
	}
	return data, nil
}

func encodeSecretPayload(raw []byte) (string, string) {
	if utf8.Valid(raw) && !bytes.ContainsRune(raw, 0) {
		return string(raw), "utf8"
	}
	return base64.StdEncoding.EncodeToString(raw), "base64"
}

var secretListCmd = &cobra.Command{
	Use:   "list",
	Short: "List secrets",
	Args:  noArgs("use --service <name> to filter by service"),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, apiClient, _, err := resolveResourceClient(cmd)
		if err != nil {
			return err
		}
		service, _ := cmd.Flags().GetString("service")
		noticeIfDefaultEnvironmentForArg(env, service)
		return RunResourceList(cmd.Context(), env, apiClient, secretKind, service, env.Environment)
	},
}

var secretDeleteCmd = &cobra.Command{
	Use:   "delete <key>",
	Short: "Delete a secret (all versions, or a specific --version)",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, _, delClient, err := resolveResourceClient(cmd)
		if err != nil {
			return err
		}
		service, _ := cmd.Flags().GetString("service")
		yes, _ := cmd.Flags().GetBool("yes")
		version, _ := cmd.Flags().GetInt("version")
		if cmd.Flags().Changed("version") && version <= 0 {
			return clierror.ErrUsage("--version must be a positive integer")
		}
		noticeIfDefaultEnvironmentForArg(env, service)
		return RunResourceDelete(cmd.Context(), env, delClient, secretKind, ResourceDeleteArgs{
			Key:         args[0],
			Service:     service,
			Environment: env.Environment,
			Version:     version,
			Yes:         yes,
		})
	},
}

func init() {
	for _, sub := range []*cobra.Command{secretGetCmd, secretSetCmd, secretListCmd, secretDeleteCmd} {
		sub.Flags().String("service", "", "Filter by service ID or name")
		sub.Flags().String("env", "", "Target environment")
	}
	secretSetCmd.Flags().String("type", "", "Secret type: text or file (defaults to file with --from-file; omitted preserves existing type on update)")
	secretSetCmd.Flags().String("from-file", "", "Read secret value from a local file path (or '-' for stdin); defaults --type to file")
	secretDeleteCmd.Flags().BoolP("yes", "y", false, "Skip the confirmation prompt")
	secretDeleteCmd.Flags().Int("version", 0, "Delete only a specific secret version (default: delete all versions)")
	secretCmd.AddCommand(secretGetCmd, secretSetCmd, secretListCmd, secretDeleteCmd)
	rootCmd.AddCommand(secretCmd)
}
