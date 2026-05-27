package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/fatih/color"
	"github.com/manmohanmirkar123/kube-fn/internal/client"
	"github.com/spf13/cobra"
)

func newLogsCmd() *cobra.Command {
	var (
		tail       int64
		follow     bool
		since      time.Duration
		timestamps bool
		revision   string
		pod        string
	)

	cmd := &cobra.Command{
		Use:   "logs <function-name>",
		Short: "Fetch or stream function logs",
		Long: `Fetch or stream logs from a function's pods.

Log levels are color-coded:
  ERROR → red
  WARN  → yellow
  INFO  → blue
  DEBUG → gray

Examples:
  fn logs my-api
  fn logs my-api -f                        # follow (stream)
  fn logs my-api --tail 500
  fn logs my-api --since 1h
  fn logs my-api --revision my-api-00003   # specific revision
  fn logs my-api --timestamps`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts := client.LogOptions{
				TailLines:  tail,
				Follow:     follow,
				Since:      since,
				Timestamps: timestamps,
				Revision:   revision,
				Pod:        pod,
			}

			rc, err := apiClient.StreamLogs(cmd.Context(), args[0], opts)
			if err != nil {
				return fmt.Errorf("streaming logs: %w", err)
			}
			defer rc.Close()

			return coloriseLogs(rc, os.Stdout, args[0])
		},
	}

	cmd.Flags().Int64VarP(&tail, "tail", "t", 100, "Number of recent log lines to show")
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "Stream logs continuously")
	cmd.Flags().DurationVar(&since, "since", 0, "Show logs since duration (e.g. 1h, 30m)")
	cmd.Flags().BoolVar(&timestamps, "timestamps", false, "Include timestamps")
	cmd.Flags().StringVar(&revision, "revision", "", "Filter by revision name")
	cmd.Flags().StringVar(&pod, "pod", "", "Filter by pod name")

	return cmd
}

// coloriseLogs reads lines from r and writes them to w with colour-coded levels.
func coloriseLogs(r io.Reader, w io.Writer, fnName string) error {
	prefix := color.HiBlackString("[" + fnName + "] ")
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)

	for scanner.Scan() {
		line := scanner.Text()
		colorLine := colourLogLine(line)
		fmt.Fprintln(w, prefix+colorLine)
	}
	return scanner.Err()
}

func colourLogLine(line string) string {
	upper := strings.ToUpper(line)
	switch {
	case strings.Contains(upper, "ERROR") || strings.Contains(upper, "FATAL") || strings.Contains(upper, "PANIC"):
		return color.RedString(line)
	case strings.Contains(upper, "WARN") || strings.Contains(upper, "WARNING"):
		return color.YellowString(line)
	case strings.Contains(upper, "INFO"):
		return color.BlueString(line)
	case strings.Contains(upper, "DEBUG") || strings.Contains(upper, "TRACE"):
		return color.HiBlackString(line)
	default:
		return line
	}
}
