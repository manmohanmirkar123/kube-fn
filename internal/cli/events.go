package cli

import (
	"fmt"
	"os"

	"github.com/fatih/color"
	"github.com/manmohanmirkar123/kube-fn/internal/client"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

func newEventsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "events <function-name>",
		Short: "List Kubernetes events related to a function",
		Long: `Lists recent Kubernetes events associated with the function,
its pods, deployments, and autoscaler.

Examples:
  fn events my-api
  fn events my-api --watch`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runEvents(cmd, args[0])
		},
	}
	return cmd
}

func runEvents(cmd *cobra.Command, name string) error {
	events, err := apiClient.ListEvents(cmd.Context(), name)
	if err != nil {
		return fmt.Errorf("listing events: %w", err)
	}

	if len(events) == 0 {
		fmt.Println("  No events found.")
		return nil
	}

	fmt.Println()
	table := tablewriter.NewWriter(os.Stdout)
	table.SetHeader([]string{"TIME", "TYPE", "REASON", "MESSAGE"})
	table.SetBorder(false)
	table.SetColumnSeparator("  ")
	table.SetHeaderAlignment(tablewriter.ALIGN_LEFT)
	table.SetAlignment(tablewriter.ALIGN_LEFT)
	table.SetAutoWrapText(true)
	table.SetColWidth(60)

	for _, ev := range events {
		typeStr := eventTypeColor(ev.Type)
		message := truncate(ev.Message, 80)
		table.Append([]string{
			ev.Time.Format("15:04:05"),
			typeStr,
			ev.Reason,
			message,
		})
	}
	table.Render()
	fmt.Println()
	return nil
}

func eventTypeColor(t string) string {
	switch t {
	case "Warning":
		return color.YellowString(t)
	case "Normal":
		return color.GreenString(t)
	default:
		return t
	}
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen-3] + "..."
}

func printEventTable(events []client.Event) {
	if len(events) == 0 {
		return
	}
	fmt.Printf("\n  %s\n", color.WhiteString("Recent Events:"))
	for _, ev := range events {
		icon := "•"
		if ev.Type == "Warning" {
			icon = color.YellowString("!")
		}
		fmt.Printf("    %s %-20s %s\n", icon, ev.Reason, truncate(ev.Message, 60))
	}
}
