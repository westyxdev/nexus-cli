package cmd

import (
	"github.com/spf13/cobra"
)

var flagCmd = &cobra.Command{
	Use:   "flag",
	Short: "Manage feature flags",
}

var flagGetCmd = &cobra.Command{
	Use:   "get <key>",
	Short: "Get a feature flag value",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, apiClient, _, err := resolveResourceClient(cmd)
		if err != nil {
			return err
		}
		service, _ := cmd.Flags().GetString("service")
		noticeIfDefaultEnvironmentForArg(env, service)
		return RunResourceGet(cmd.Context(), env, apiClient, flagKind, args[0], service, env.Environment)
	},
}

var flagSetCmd = &cobra.Command{
	Use:   "set <key> <value>",
	Short: "Set a feature flag value",
	Args:  exactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, apiClient, _, err := resolveResourceClient(cmd)
		if err != nil {
			return err
		}
		service, _ := cmd.Flags().GetString("service")
		noticeIfDefaultEnvironmentForArg(env, service)
		return RunResourceSet(cmd.Context(), env, apiClient, flagKind, ResourceSetArgs{
			Key: args[0], Value: args[1], Service: service, Environment: env.Environment,
		})
	},
}

var flagListCmd = &cobra.Command{
	Use:   "list",
	Short: "List feature flags",
	Args:  noArgs("use --service <name> to filter by service"),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, apiClient, _, err := resolveResourceClient(cmd)
		if err != nil {
			return err
		}
		service, _ := cmd.Flags().GetString("service")
		noticeIfDefaultEnvironmentForArg(env, service)
		return RunResourceList(cmd.Context(), env, apiClient, flagKind, service, env.Environment)
	},
}

var flagDeleteCmd = &cobra.Command{
	Use:   "delete <key>",
	Short: "Delete a feature flag",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, _, delClient, err := resolveResourceClient(cmd)
		if err != nil {
			return err
		}
		service, _ := cmd.Flags().GetString("service")
		yes, _ := cmd.Flags().GetBool("yes")
		noticeIfDefaultEnvironmentForArg(env, service)
		return RunResourceDelete(cmd.Context(), env, delClient, flagKind, ResourceDeleteArgs{
			Key:         args[0],
			Service:     service,
			Environment: env.Environment,
			Yes:         yes,
		})
	},
}

func init() {
	for _, sub := range []*cobra.Command{flagGetCmd, flagSetCmd, flagListCmd, flagDeleteCmd} {
		sub.Flags().String("service", "", "Filter by service ID or name")
		sub.Flags().String("env", "", "Target environment")
	}
	flagDeleteCmd.Flags().BoolP("yes", "y", false, "Skip the confirmation prompt")
	flagCmd.AddCommand(flagGetCmd, flagSetCmd, flagListCmd, flagDeleteCmd)
	rootCmd.AddCommand(flagCmd)
}
