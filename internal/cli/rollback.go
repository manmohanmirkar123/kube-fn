package cli

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

func newRollbackCmd() *cobra.Command {
	var (
		revision string
		yes      bool
	)

	cmd := &cobra.Command{
		Use:   "rollback <function-name>",
		Short: "Roll back a function to a previous revision",
		Long: `Rolls back a function to either the previous revision or a specific one.
The rollback creates a new deployment pointing to the target revision's image
and configuration. It does not modify revision history.

Examples:
  fn rollback my-api                           # roll back to previous revision
  fn rollback my-api --revision my-api-00002   # roll back to specific revision
  fn rollback my-api --yes                     # skip confirmation`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]

			// Show current + target revision info
			fn, err := apiClient.GetFunction(cmd.Context(), name)
			if err != nil {
				return err
			}

			targetRevision := revision
			if targetRevision == "" {
				targetRevision = fn.PreviousRevision
			}
			if targetRevision == "" {
				return fmt.Errorf("no previous revision found for %s", name)
			}

			fmt.Println()
			fmt.Printf("  %-20s %s\n", "Function:", color.WhiteString(name))
			fmt.Printf("  %-20s %s\n", "Current revision:", color.YellowString(fn.CurrentRevision))
			fmt.Printf("  %-20s %s\n", "Target revision:", color.GreenString(targetRevision))
			fmt.Println()

			if !yes {
				fmt.Printf("  Roll back to %s? [y/N]: ", color.GreenString(targetRevision))
				reader := bufio.NewReader(os.Stdin)
				answer, _ := reader.ReadString('\n')
				answer = strings.TrimSpace(strings.ToLower(answer))
				if answer != "y" && answer != "yes" {
					fmt.Println("  Cancelled.")
					return nil
				}
			}

			result, err := apiClient.Rollback(cmd.Context(), name, targetRevision)
			if err != nil {
				return fmt.Errorf("rolling back: %w", err)
			}

			printSuccess("Rolled back %s → %s", color.WhiteString(name), color.GreenString(result.CurrentRevision))
			if result.URL != "" {
				fmt.Printf("  URL: %s\n", color.CyanString(result.URL))
			}
			fmt.Println()
			return nil
		},
	}

	cmd.Flags().StringVar(&revision, "revision", "", "Target revision name (default: previous revision)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip confirmation")
	return cmd
}
