package cli

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

func newDeleteCmd() *cobra.Command {
	var yes bool

	cmd := &cobra.Command{
		Use:   "delete <function-name>",
		Short: "Delete a function and all its revisions",
		Long: `Deletes the function, all its Revisions, associated Triggers, Services,
and Ingress rules. This is irreversible.

Examples:
  fn delete my-api
  fn delete my-api --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]

			if !yes {
				fmt.Printf("\n  %s Delete function %s and all its revisions? [y/N]: ",
					color.YellowString("⚠"), color.WhiteString(name))
				reader := bufio.NewReader(os.Stdin)
				answer, _ := reader.ReadString('\n')
				answer = strings.TrimSpace(strings.ToLower(answer))
				if answer != "y" && answer != "yes" {
					fmt.Println("  Cancelled.")
					return nil
				}
			}

			fmt.Printf("  Deleting %s...\n", color.WhiteString(name))
			if err := apiClient.DeleteFunction(cmd.Context(), name); err != nil {
				return fmt.Errorf("deleting function: %w", err)
			}

			printSuccess("Deleted %s", name)
			return nil
		},
	}

	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip confirmation prompt")
	return cmd
}
