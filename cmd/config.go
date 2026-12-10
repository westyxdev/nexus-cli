package cmd

import (
	"github.com/spf13/cobra"
)

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "Manage configs",
}

var configGetCmd = &cobra.Command{
	Use:   "get <key>",
	Short: "Get a config value",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, apiClient, _, err := resolveResourceClient(cmd)
		if err != nil {
			return err
		}
		service, _ := cmd.Flags().GetString("service")
		noticeIfDefaultEnvironmentForArg(env, service)
		return RunResourceGet(cmd.Context(), env, apiClient, configKind, args[0], service, env.Environment)
	},
}

var configSetCmd = &cobra.Command{
	Use:   "set <key> <value>",
	Short: "Set a config value",
	Args:  exactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, apiClient, _, err := resolveResourceClient(cmd)
		if err != nil {
			return err
		}
		service, _ := cmd.Flags().GetString("service")
		asJSON, _ := cmd.Flags().GetBool("json")
		noticeIfDefaultEnvironmentForArg(env, service)
		return RunResourceSet(cmd.Context(), env, apiClient, configKind, ResourceSetArgs{
			Key: args[0], Value: args[1], Service: service, Environment: env.Environment, JSON: asJSON,
		})
	},
}

var configListCmd = &cobra.Command{
	Use:   "list",
	Short: "List configs",
	Args:  noArgs("use --service <name> to filter by service"),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, apiClient, _, err := resolveResourceClient(cmd)
		if err != nil {
			return err
		}
		service, _ := cmd.Flags().GetString("service")
		noticeIfDefaultEnvironmentForArg(env, service)
		return RunResourceList(cmd.Context(), env, apiClient, configKind, service, env.Environment)
	},
}

var configDeleteCmd = &cobra.Command{
	Use:   "delete <key>",
	Short: "Delete a config",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, _, delClient, err := resolveResourceClient(cmd)
		if err != nil {
			return err
		}
		service, _ := cmd.Flags().GetString("service")
		yes, _ := cmd.Flags().GetBool("yes")
		noticeIfDefaultEnvironmentForArg(env, service)
		return RunResourceDelete(cmd.Context(), env, delClient, configKind, ResourceDeleteArgs{
			Key:         args[0],
			Service:     service,
			Environment: env.Environment,
			Yes:         yes,
		})
	},
}

func init() {
	for _, sub := range []*cobra.Command{configGetCmd, configSetCmd, configListCmd, configDeleteCmd} {
		sub.Flags().String("service", "", "Filter by service ID or name")
		sub.Flags().String("env", "", "Target environment")
	}
	configSetCmd.Flags().Bool("json", false, "Parse value as raw JSON (number, boolean, object, array, null) instead of a string")
	configDeleteCmd.Flags().BoolP("yes", "y", false, "Skip the confirmation prompt")
	configCmd.AddCommand(configGetCmd, configSetCmd, configListCmd, configDeleteCmd)
	rootCmd.AddCommand(configCmd)
}
