package cli

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// fnConfig is the fn.yaml file format.
type fnConfig struct {
	Name    string            `yaml:"name"`
	Runtime string            `yaml:"runtime"`
	Handler string            `yaml:"handler"`
	Memory  string            `yaml:"memory"`
	Timeout int               `yaml:"timeout"`
	Scaling scalingConfig     `yaml:"scaling"`
	Env     map[string]string `yaml:"env,omitempty"`
	Secrets []secretMount     `yaml:"secrets,omitempty"`
	Triggers []triggerConfig  `yaml:"triggers,omitempty"`
	Build   *buildConfig      `yaml:"build,omitempty"`
}

type scalingConfig struct {
	MinReplicas     int  `yaml:"minReplicas"`
	MaxReplicas     int  `yaml:"maxReplicas"`
	ScaleToZero     bool `yaml:"scaleToZero"`
	CooldownSeconds int  `yaml:"cooldownSeconds"`
}

type secretMount struct {
	Name string `yaml:"name"`
	Env  string `yaml:"env"`
}

type triggerConfig struct {
	Type string          `yaml:"type"`
	HTTP *httpTrigger    `yaml:"http,omitempty"`
	Kafka *kafkaTrigger  `yaml:"kafka,omitempty"`
	Cron *cronTrigger    `yaml:"cron,omitempty"`
}

type httpTrigger struct {
	Path    string   `yaml:"path"`
	Methods []string `yaml:"methods"`
	CORS    bool     `yaml:"cors"`
}

type kafkaTrigger struct {
	Brokers       []string `yaml:"brokers"`
	Topic         string   `yaml:"topic"`
	ConsumerGroup string   `yaml:"consumerGroup"`
}

type cronTrigger struct {
	Schedule string `yaml:"schedule"`
	Timezone string `yaml:"timezone"`
}

type buildConfig struct {
	Builder string `yaml:"builder"`
}

func newInitCmd() *cobra.Command {
	var nonInteractive bool
	var runtime, handler, memory string
	var timeout, minReplicas, maxReplicas int

	cmd := &cobra.Command{
		Use:   "init [name]",
		Short: "Initialise a new function project in the current directory",
		Long: `Creates a fn.yaml configuration file in the current directory.

Detects the runtime automatically from project files:
  requirements.txt → python3.11
  package.json     → nodejs20
  go.mod           → go1.22
  Cargo.toml       → rust1.76
  pom.xml          → java21

Examples:
  fn init my-api
  fn init my-api --runtime python3.11 --handler app.handler --non-interactive`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := ""
			if len(args) > 0 {
				name = args[0]
			}

			if _, err := os.Stat("fn.yaml"); err == nil {
				return fmt.Errorf("fn.yaml already exists in current directory. Remove it first or edit it directly")
			}

			if nonInteractive {
				return runNonInteractiveInit(name, runtime, handler, memory, timeout, minReplicas, maxReplicas)
			}
			return runInteractiveInit(name)
		},
	}

	cmd.Flags().BoolVar(&nonInteractive, "non-interactive", false, "Skip prompts (for CI)")
	cmd.Flags().StringVar(&runtime, "runtime", "", "Runtime (python3.11, nodejs20, go1.22, …)")
	cmd.Flags().StringVar(&handler, "handler", "", "Handler entrypoint (e.g. app.handler)")
	cmd.Flags().StringVar(&memory, "memory", "256Mi", "Memory limit")
	cmd.Flags().IntVar(&timeout, "timeout", 30, "Timeout in seconds")
	cmd.Flags().IntVar(&minReplicas, "min-replicas", 0, "Minimum replicas (0 = scale-to-zero)")
	cmd.Flags().IntVar(&maxReplicas, "max-replicas", 10, "Maximum replicas")
	return cmd
}

func detectRuntime() string {
	checks := []struct {
		file    string
		runtime string
	}{
		{"requirements.txt", "python3.11"},
		{"pyproject.toml", "python3.11"},
		{"package.json", "nodejs20"},
		{"go.mod", "go1.22"},
		{"Cargo.toml", "rust1.76"},
		{"pom.xml", "java21"},
		{"build.gradle", "java21"},
		{"Gemfile", "ruby3.2"},
	}
	for _, c := range checks {
		if _, err := os.Stat(c.file); err == nil {
			return c.runtime
		}
	}
	return "python3.11"
}

func defaultHandler(runtime string) string {
	switch {
	case strings.HasPrefix(runtime, "python"):
		return "app.handler"
	case strings.HasPrefix(runtime, "nodejs"):
		return "index.handler"
	case strings.HasPrefix(runtime, "go"):
		return "main"
	case strings.HasPrefix(runtime, "java"):
		return "com.example.Handler::handleRequest"
	case strings.HasPrefix(runtime, "rust"):
		return "handler"
	default:
		return "handler"
	}
}

func prompt(reader *bufio.Reader, question, defaultVal string) string {
	if defaultVal != "" {
		fmt.Printf("  %s [%s]: ", color.CyanString(question), color.YellowString(defaultVal))
	} else {
		fmt.Printf("  %s: ", color.CyanString(question))
	}
	answer, _ := reader.ReadString('\n')
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return defaultVal
	}
	return answer
}

func runInteractiveInit(name string) error {
	reader := bufio.NewReader(os.Stdin)
	detectedRuntime := detectRuntime()

	fmt.Println()
	fmt.Println(color.CyanString("  kube-fn function initialiser"))
	fmt.Println(color.WhiteString("  ─────────────────────────────"))
	fmt.Println()

	if name == "" {
		wd, _ := os.Getwd()
		name = filepath.Base(wd)
		name = prompt(reader, "Function name", name)
	}

	runtime := prompt(reader, "Runtime", detectedRuntime)
	handler := prompt(reader, "Handler", defaultHandler(runtime))
	memory := prompt(reader, "Memory limit", "256Mi")
	timeoutStr := prompt(reader, "Timeout (seconds)", "30")
	minStr := prompt(reader, "Min replicas (0 = scale-to-zero)", "0")
	maxStr := prompt(reader, "Max replicas", "10")

	timeout := 30
	_, _ = fmt.Sscan(timeoutStr, &timeout)
	minReplicas := 0
	_, _ = fmt.Sscan(minStr, &minReplicas)
	maxReplicas := 10
	_, _ = fmt.Sscan(maxStr, &maxReplicas)

	_ = memory // stored in fn.yaml resources field

	fn := &fnConfig{
		Name:    name,
		Runtime: runtime,
		Handler: handler,
		Memory:  memory,
		Timeout: timeout,
		Scaling: scalingConfig{
			MinReplicas:     minReplicas,
			MaxReplicas:     maxReplicas,
			ScaleToZero:     minReplicas == 0,
			CooldownSeconds: 60,
		},
		Triggers: []triggerConfig{
			{
				Type: "http",
				HTTP: &httpTrigger{
					Path:    "/",
					Methods: []string{"GET", "POST"},
					CORS:    true,
				},
			},
		},
	}

	return writeFnYAML(fn)
}

func runNonInteractiveInit(name, runtime, handler, memory string, timeout, min, max int) error {
	if name == "" {
		wd, _ := os.Getwd()
		name = filepath.Base(wd)
	}
	if runtime == "" {
		runtime = detectRuntime()
	}
	if handler == "" {
		handler = defaultHandler(runtime)
	}
	if memory == "" {
		memory = "256Mi"
	}
	if timeout == 0 {
		timeout = 30
	}
	if max == 0 {
		max = 10
	}

	fn := &fnConfig{
		Name:    name,
		Runtime: runtime,
		Handler: handler,
		Memory:  memory,
		Timeout: timeout,
		Scaling: scalingConfig{
			MinReplicas:     min,
			MaxReplicas:     max,
			ScaleToZero:     min == 0,
			CooldownSeconds: 60,
		},
		Triggers: []triggerConfig{
			{Type: "http", HTTP: &httpTrigger{Path: "/", Methods: []string{"GET", "POST"}}},
		},
	}
	return writeFnYAML(fn)
}

func writeFnYAML(fn *fnConfig) error {
	data, err := yaml.Marshal(fn)
	if err != nil {
		return err
	}
	if err := os.WriteFile("fn.yaml", data, 0644); err != nil {
		return err
	}
	fmt.Println()
	printSuccess("Created fn.yaml")
	fmt.Printf("\n  Next steps:\n")
	fmt.Printf("    %s   # deploy to Kubernetes\n", color.CyanString("fn deploy"))
	fmt.Printf("    %s  # check status\n", color.CyanString("fn status"))
	fmt.Println()
	return nil
}
