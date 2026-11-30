package cmd

import (
	"github.com/spf13/cobra"
)

var secretCmd = &cobra.Command{
	Use:   "secret",
	Short: "Manage secrets",
}

var secretGetCmd = &cobra.Command{
	Use:   "get <key>",
	Short: "Get a secret value",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		service, _ := cmd.Flags().GetString("service")
		noticeIfDefaultEnvironmentForArg(env, service)
		return RunResourceGet(cmd.Context(), env, env.Client, secretKind, args[0], service, env.Environment)
	},
}

var secretSetCmd = &cobra.Command{
	Use:   "set <key> <value>",
	Short: "Set a secret value",
	Args:  exactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		service, _ := cmd.Flags().GetString("service")
		secretType, _ := cmd.Flags().GetString("type")
		noticeIfDefaultEnvironmentForArg(env, service)
		return RunResourceSet(cmd.Context(), env, env.Client, secretKind, ResourceSetArgs{
			Key: args[0], Value: args[1], Service: service, Environment: env.Environment, SecretType: secretType,
		})
	},
}

var secretListCmd = &cobra.Command{
	Use:   "list",
	Short: "List secrets",
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		service, _ := cmd.Flags().GetString("service")
		noticeIfDefaultEnvironmentForArg(env, service)
		return RunResourceList(cmd.Context(), env, env.Client, secretKind, service, env.Environment)
	},
}

func init() {
	for _, sub := range []*cobra.Command{secretGetCmd, secretSetCmd, secretListCmd} {
		sub.Flags().String("service", "", "Filter by service ID or name")
		sub.Flags().String("env", "", "Target environment")
	}
	secretSetCmd.Flags().String("type", "", "Secret type: text or file (omitted preserves existing type on update)")
	secretCmd.AddCommand(secretGetCmd, secretSetCmd, secretListCmd)
	rootCmd.AddCommand(secretCmd)
}
