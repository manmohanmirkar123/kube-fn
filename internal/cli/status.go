package cli

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/fatih/color"
	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
)

func newStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status [function-name]",
		Short: "Show function status",
		Long: `Without an argument, lists all functions in the current namespace.
With a function name, shows detailed status including replicas, URL,
traffic split, recent events, and resource usage.

Examples:
  fn status                 # list all functions
  fn status my-api          # detailed view for my-api`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return runStatusList(cmd)
			}
			return runStatusDetail(cmd, args[0])
		},
	}
}

func runStatusList(cmd *cobra.Command) error {
	functions, err := apiClient.ListFunctions(cmd.Context())
	if err != nil {
		return fmt.Errorf("listing functions: %w", err)
	}

	if len(functions) == 0 {
		fmt.Println("\n  No functions deployed in namespace", color.CyanString(cfg.Namespace))
		fmt.Printf("  Run %s to deploy your first function.\n\n", color.CyanString("fn deploy"))
		return nil
	}

	fmt.Println()
	table := tablewriter.NewWriter(os.Stdout)
	table.SetHeader([]string{"NAME", "RUNTIME", "STATUS", "REPLICAS", "URL", "AGE"})
	table.SetBorder(false)
	table.SetColumnSeparator("  ")
	table.SetHeaderAlignment(tablewriter.ALIGN_LEFT)
	table.SetAlignment(tablewriter.ALIGN_LEFT)
	table.SetAutoWrapText(false)

	for _, fn := range functions {
		age := formatAge(fn.Age)
		url := fn.URL
		if url == "" {
			url = color.HiBlackString("—")
		}
		table.Append([]string{
			color.WhiteString(fn.Name),
			fn.Runtime,
			statusColor(fn.Status),
			fmt.Sprintf("%d", fn.ReadyReplicas),
			url,
			age,
		})
	}
	table.Render()
	fmt.Printf("\n  Namespace: %s\n\n", color.CyanString(cfg.Namespace))
	return nil
}

func runStatusDetail(cmd *cobra.Command, name string) error {
	fn, err := apiClient.GetFunction(cmd.Context(), name)
	if err != nil {
		return fmt.Errorf("getting function status: %w", err)
	}

	revisions, _ := apiClient.ListRevisions(cmd.Context(), name)
	events, _ := apiClient.ListEvents(cmd.Context(), name)

	fmt.Println()
	fmt.Printf("  %s\n", color.WhiteString("Function: "+fn.Name))
	fmt.Printf("  %s\n\n", strings.Repeat("─", 50))

	fmt.Printf("  %-20s %s\n", "Namespace:", fn.Namespace)
	fmt.Printf("  %-20s %s\n", "Runtime:", fn.Runtime)
	fmt.Printf("  %-20s %s\n", "Handler:", fn.Handler)
	fmt.Printf("  %-20s %s\n", "Status:", statusColor(fn.Status))
	fmt.Printf("  %-20s %d / %d ready\n", "Replicas:", fn.ReadyReplicas, fn.MaxReplicas)
	fmt.Printf("  %-20s %d–%d (scale-to-zero: %v)\n",
		"Scaling:", fn.MinReplicas, fn.MaxReplicas, fn.ScaleToZero)
	if fn.URL != "" {
		fmt.Printf("  %-20s %s\n", "URL:", color.CyanString(fn.URL))
	}
	fmt.Printf("  %-20s %s\n", "Current Revision:", color.YellowString(fn.CurrentRevision))
	if fn.PreviousRevision != "" {
		fmt.Printf("  %-20s %s\n", "Previous Revision:", color.HiBlackString(fn.PreviousRevision))
	}
	fmt.Println()

	if len(fn.Traffic) > 0 {
		fmt.Printf("  %s\n", color.WhiteString("Traffic Split:"))
		for _, t := range fn.Traffic {
			bar := trafficBar(t.Weight)
			fmt.Printf("    %-30s %s %d%%\n", t.RevisionName, bar, t.Weight)
		}
		fmt.Println()
	}

	if len(revisions) > 0 {
		fmt.Printf("  %s\n", color.WhiteString("Revision History:"))
		for _, r := range revisions {
			active := "  "
			if r.Name == fn.CurrentRevision {
				active = color.GreenString("▶ ")
			}
			fmt.Printf("    %s%-30s  %-10s  %d%% traffic  %s\n",
				active, r.Name, statusColor(r.Phase),
				r.TrafficWeight, formatAge(r.CreatedAt))
		}
		fmt.Println()
	}

	if len(events) > 0 {
		limit := 5
		if len(events) < limit {
			limit = len(events)
		}
		fmt.Printf("  %s\n", color.WhiteString("Recent Events:"))
		printEventTable(events[:limit])
		fmt.Println()
	}
	return nil
}

func trafficBar(weight int32) string {
	filled := int(weight / 5)
	bar := ""
	for i := 0; i < 20; i++ {
		if i < filled {
			bar += color.GreenString("█")
		} else {
			bar += color.HiBlackString("░")
		}
	}
	return bar
}

func formatAge(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}
