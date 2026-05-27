package cli

import (
	"fmt"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

func newScaleCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "scale",
		Short: "Manage function scaling",
	}

	cmd.AddCommand(newScaleSetCmd(), newScaleInfoCmd(), newScaleZeroCmd())
	return cmd
}

func newScaleSetCmd() *cobra.Command {
	var min, max int32

	cmd := &cobra.Command{
		Use:   "set <function-name>",
		Short: "Set replica bounds for a function",
		Long: `Set the minimum and maximum replica count for a function.
Setting min to 0 enables scale-to-zero.

Examples:
  fn scale set my-api --min 1 --max 10
  fn scale set my-api --min 0 --max 5   # enable scale-to-zero`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]

			if !cmd.Flags().Changed("min") && !cmd.Flags().Changed("max") {
				return fmt.Errorf("at least one of --min or --max must be specified")
			}

			// Fetch current to fill in defaults
			fn, err := apiClient.GetFunction(cmd.Context(), name)
			if err != nil {
				return err
			}

			curMin := fn.MinReplicas
			curMax := fn.MaxReplicas
			if cmd.Flags().Changed("min") {
				curMin = min
			}
			if cmd.Flags().Changed("max") {
				curMax = max
			}

			if curMin > curMax {
				return fmt.Errorf("--min (%d) cannot exceed --max (%d)", curMin, curMax)
			}

			if err := apiClient.Scale(cmd.Context(), name, curMin, curMax); err != nil {
				return fmt.Errorf("scaling: %w", err)
			}
			printSuccess("Scaled %s: min=%d max=%d", color.WhiteString(name), curMin, curMax)
			return nil
		},
	}

	cmd.Flags().Int32Var(&min, "min", 0, "Minimum replicas")
	cmd.Flags().Int32Var(&max, "max", 10, "Maximum replicas")
	return cmd
}

func newScaleInfoCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "info <function-name>",
		Short: "Show autoscaling configuration and current state",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			fn, err := apiClient.GetFunction(cmd.Context(), args[0])
			if err != nil {
				return err
			}

			fmt.Println()
			fmt.Printf("  %-20s %s\n", "Function:", color.WhiteString(fn.Name))
			fmt.Printf("  %-20s %d\n", "Current Replicas:", fn.ReadyReplicas)
			fmt.Printf("  %-20s %d\n", "Min Replicas:", fn.MinReplicas)
			fmt.Printf("  %-20s %d\n", "Max Replicas:", fn.MaxReplicas)
			fmt.Printf("  %-20s %v\n", "Scale-to-zero:", fn.ScaleToZero)
			fmt.Println()
			return nil
		},
	}
}

func newScaleZeroCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "zero <function-name>",
		Short: "Immediately scale a function to zero replicas",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if err := apiClient.ScaleToZero(cmd.Context(), name); err != nil {
				return fmt.Errorf("scaling to zero: %w", err)
			}
			printSuccess("Scaled %s to zero replicas", color.WhiteString(name))
			return nil
		},
	}
}
