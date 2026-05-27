package cli

import (
	"fmt"
	"os"

	"github.com/fatih/color"
	"github.com/manmohanmirkar123/kube-fn/internal/client"
	"github.com/manmohanmirkar123/kube-fn/internal/config"
	"github.com/manmohanmirkar123/kube-fn/pkg/version"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var (
	cfgFile   string
	cfg       *config.Config
	apiClient *client.Client
)

// Execute is the CLI entrypoint.
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, color.RedString("Error: %v", err))
		os.Exit(1)
	}
}

var rootCmd = &cobra.Command{
	Use:   "fn",
	Short: "kube-fn — Kubernetes Serverless Platform CLI",
	Long: color.CyanString(`
  ██╗  ██╗██╗   ██╗██████╗ ███████╗       ███████╗███╗   ██╗
  ██║ ██╔╝██║   ██║██╔══██╗██╔════╝       ██╔════╝████╗  ██║
  █████╔╝ ██║   ██║██████╔╝█████╗  ██████╗█████╗  ██╔██╗ ██║
  ██╔═██╗ ██║   ██║██╔══██╗██╔══╝  ╚═════╝██╔══╝  ██║╚██╗██║
  ██║  ██╗╚██████╔╝██████╔╝███████╗       ██║     ██║ ╚████║
  ╚═╝  ╚═╝ ╚═════╝ ╚═════╝ ╚══════╝       ╚═╝     ╚═╝  ╚═══╝
`) + `
Heroku + AWS Lambda for Kubernetes — deploy functions, not YAML.

Examples:
  fn init my-api            # initialise a new function project
  fn deploy                 # build & deploy from current directory
  fn status                 # list all functions
  fn logs my-api -f         # stream live logs
  fn rollback my-api        # roll back to the previous revision
`,
	SilenceUsage: true,
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		// version and completion don't need API access
		if cmd.Name() == "version" || cmd.Name() == "completion" {
			return nil
		}
		var err error
		cfg, err = config.Load(cfgFile)
		if err != nil {
			return fmt.Errorf("loading config: %w", err)
		}
		if ns := viper.GetString("namespace"); ns != "" {
			cfg.Namespace = ns
		}
		if ctx := viper.GetString("context"); ctx != "" {
			cfg.Context = ctx
		}
		apiClient = client.New(cfg.APIServer, cfg.Token, cfg.Namespace)
		return nil
	},
}

func init() {
	rootCmd.PersistentFlags().StringVar(&cfgFile, "config", "", "config file (default ~/.fn/config.yaml)")
	rootCmd.PersistentFlags().StringP("namespace", "n", "", "Kubernetes namespace")
	rootCmd.PersistentFlags().String("context", "", "kubeconfig context")
	rootCmd.PersistentFlags().String("api-url", "", "kube-fn API server URL")
	rootCmd.PersistentFlags().StringP("output", "o", "table", "Output format: table, json, yaml")
	rootCmd.PersistentFlags().BoolP("verbose", "v", false, "Verbose output")

	viper.BindPFlag("namespace", rootCmd.PersistentFlags().Lookup("namespace"))
	viper.BindPFlag("context", rootCmd.PersistentFlags().Lookup("context"))
	viper.BindPFlag("api-server", rootCmd.PersistentFlags().Lookup("api-url"))
	viper.BindPFlag("output", rootCmd.PersistentFlags().Lookup("output"))

	rootCmd.AddCommand(
		newInitCmd(),
		newDeployCmd(),
		newDeleteCmd(),
		newLogsCmd(),
		newScaleCmd(),
		newEventsCmd(),
		newRollbackCmd(),
		newStatusCmd(),
		newVersionCmd(),
		newConfigCmd(),
	)
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the fn CLI version",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Println(version.String())
		},
	}
}

func newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "View and modify fn configuration",
	}

	viewCmd := &cobra.Command{
		Use:   "view",
		Short: "Print current configuration",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(cfgFile)
			if err != nil {
				return err
			}
			fmt.Printf("API Server:     %s\n", cfg.APIServer)
			fmt.Printf("Namespace:      %s\n", cfg.Namespace)
			fmt.Printf("Registry:       %s\n", cfg.Registry)
			fmt.Printf("TLS Verify:     %v\n", cfg.TLSVerify)
			fmt.Printf("Config File:    %s\n", config.ConfigFilePath())
			return nil
		},
	}

	setCmd := &cobra.Command{
		Use:   "set <key> <value>",
		Short: "Set a configuration value",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := config.Set(args[0], args[1]); err != nil {
				return err
			}
			fmt.Printf("%s %s = %s\n", color.GreenString("✓"), args[0], args[1])
			return nil
		},
	}

	cmd.AddCommand(viewCmd, setCmd)
	return cmd
}

// printSuccess prints a green success message.
func printSuccess(format string, args ...interface{}) {
	fmt.Printf(color.GreenString("✓ ")+format+"\n", args...)
}

// printWarning prints a yellow warning message.
func printWarning(format string, args ...interface{}) {
	fmt.Fprintf(os.Stderr, color.YellowString("⚠ ")+format+"\n", args...)
}

// printError prints a red error message.
func printError(format string, args ...interface{}) {
	fmt.Fprintf(os.Stderr, color.RedString("✗ ")+format+"\n", args...)
}
