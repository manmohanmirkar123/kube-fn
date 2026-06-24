package cli

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fatih/color"
	"github.com/manmohanmirkar123/kube-fn/internal/client"
	"github.com/schollz/progressbar/v3"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

func newDeployCmd() *cobra.Command {
	var (
		file      string
		canary    int
		waitReady bool
		dryRun    bool
		noCache   bool
		builder   string
		image     string
	)

	cmd := &cobra.Command{
		Use:   "deploy [fn.yaml]",
		Short: "Build and deploy a function to Kubernetes",
		Long: `Packages the current directory, builds a container image, and deploys
the function to Kubernetes. Reads configuration from fn.yaml.

Examples:
  fn deploy                          # deploy from fn.yaml in current directory
  fn deploy --file path/to/fn.yaml   # deploy from a specific config file
  fn deploy --canary 20              # canary deploy with 20% traffic weight
  fn deploy --dry-run                # preview what would be deployed
  fn deploy --image myrepo/myapp:v2  # deploy a pre-built image (skip build)`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDeploy(cmd.Context(), file, builder, image, canary, waitReady, dryRun, noCache)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "fn.yaml", "Path to fn.yaml")
	cmd.Flags().IntVar(&canary, "canary", 0, "Deploy as canary with this traffic weight (0-100)")
	cmd.Flags().BoolVar(&waitReady, "wait", true, "Wait until the deployment is healthy")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview deployment without making changes")
	cmd.Flags().BoolVar(&noCache, "no-cache", false, "Disable build layer cache")
	cmd.Flags().StringVar(&builder, "builder", "", "Override build backend: buildpacks, kaniko, buildkit")
	cmd.Flags().StringVar(&image, "image", "", "Deploy a pre-built image URI (skip build step)")

	return cmd
}

func runDeploy(ctx context.Context, file, builder, image string, canary int, wait, dryRun, noCache bool) error {
	fn, err := loadFnYAML(file)
	if err != nil {
		return fmt.Errorf("reading %s: %w", file, err)
	}

	if dryRun {
		return printDryRun(fn, canary)
	}

	fmt.Printf("\n%s Deploying %s\n\n", color.CyanString("→"), color.WhiteString(fn.Name))

	var buildID string

	if image == "" {
		// Package source into a tarball
		fmt.Printf("  %s Packaging source...\n", color.CyanString("1/4"))
		tarPath, err := packageSource(".", fn.Name)
		if err != nil {
			return fmt.Errorf("packaging source: %w", err)
		}
		defer os.Remove(tarPath)

		// Create build
		fmt.Printf("  %s Starting build (%s)...\n", color.CyanString("2/4"), firstNonEmpty(builder, "buildpacks"))
		buildReq := client.BuildCreateRequest{
			FunctionName: fn.Name,
			Namespace:    cfg.Namespace,
			Runtime:      fn.Runtime,
			Handler:      fn.Handler,
			Builder:      firstNonEmpty(builder, "buildpacks"),
			NoCache:      noCache,
		}
		build, err := apiClient.CreateBuild(ctx, buildReq)
		if err != nil {
			return fmt.Errorf("creating build: %w", err)
		}
		buildID = build.ID

		// Upload source
		f, err := os.Open(tarPath)
		if err != nil {
			return err
		}
		defer f.Close()
		if err := apiClient.UploadSource(ctx, buildID, f); err != nil {
			return fmt.Errorf("uploading source: %w", err)
		}

		// Stream build logs with progress bar
		fmt.Printf("  %s Building image...\n", color.CyanString("3/4"))
		if err := streamBuildLogs(ctx, buildID); err != nil {
			return fmt.Errorf("build failed: %w", err)
		}

		// Get final build status
		finalBuild, err := apiClient.GetBuildStatus(ctx, buildID)
		if err != nil {
			return err
		}
		if finalBuild.Phase != "Pushed" {
			return fmt.Errorf("build failed: %s", finalBuild.Message)
		}
		image = finalBuild.ImageURI
		printSuccess("Image built: %s", image)
	}

	// Deploy
	fmt.Printf("  %s Deploying to Kubernetes...\n", color.CyanString("4/4"))
	req := client.CreateFunctionRequest{
		Name:        fn.Name,
		Namespace:   cfg.Namespace,
		Runtime:     fn.Runtime,
		Handler:     fn.Handler,
		Image:       image,
		MinReplicas: int32(fn.Scaling.MinReplicas),
		MaxReplicas: int32(fn.Scaling.MaxReplicas),
		ScaleToZero: fn.Scaling.ScaleToZero,
		Timeout:     int32(fn.Timeout),
	}
	if len(fn.Env) > 0 {
		req.Env = fn.Env
	}

	var result *client.FunctionSummary
	// Try update first, create on 404
	result, err = apiClient.UpdateFunction(ctx, fn.Name, req)
	if err != nil {
		result, err = apiClient.CreateFunction(ctx, req)
		if err != nil {
			return fmt.Errorf("deploying function: %w", err)
		}
	}

	// Wait for readiness
	if wait {
		if err := waitForReady(ctx, fn.Name, 3*time.Minute); err != nil {
			printWarning("Deployment may still be in progress: %v", err)
		}
	}

	fmt.Println()
	printSuccess("Deployed %s", color.WhiteString(fn.Name))
	fmt.Printf("\n  %-16s %s\n", color.WhiteString("Namespace:"), result.Namespace)
	fmt.Printf("  %-16s %s\n", color.WhiteString("Runtime:"), result.Runtime)
	fmt.Printf("  %-16s %s\n", color.WhiteString("Status:"), statusColor(result.Status))
	if result.URL != "" {
		fmt.Printf("  %-16s %s\n", color.WhiteString("URL:"), color.CyanString(result.URL))
	}
	fmt.Println()
	fmt.Printf("  Run %s to check status\n", color.CyanString("fn status "+fn.Name))
	fmt.Println()
	return nil
}

func streamBuildLogs(ctx context.Context, buildID string) error {
	bar := progressbar.NewOptions(-1,
		progressbar.OptionSetDescription("Building"),
		progressbar.OptionSpinnerType(14),
		progressbar.OptionSetWriter(os.Stderr),
		progressbar.OptionSetWidth(40),
	)

	logs, err := apiClient.StreamBuildLogs(ctx, buildID)
	if err != nil {
		// fall back to polling
		return pollBuildStatus(ctx, buildID, bar)
	}
	defer logs.Close()

	buf := make([]byte, 4096)
	for {
		n, err := logs.Read(buf)
		if n > 0 {
			_ = bar.Add(1)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	_ = bar.Finish()
	return nil
}

func pollBuildStatus(ctx context.Context, buildID string, bar *progressbar.ProgressBar) error {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	timeout := time.NewTimer(20 * time.Minute)
	defer timeout.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timeout.C:
			return fmt.Errorf("build timed out after 20 minutes")
		case <-ticker.C:
			status, err := apiClient.GetBuildStatus(ctx, buildID)
			if err != nil {
				continue
			}
			_ = bar.Add(1)
			switch status.Phase {
			case "Pushed":
				_ = bar.Finish()
				return nil
			case "Failed":
				_ = bar.Finish()
				return fmt.Errorf("%s", status.Message)
			}
		}
	}
}

func waitForReady(ctx context.Context, name string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	bar := progressbar.NewOptions(-1,
		progressbar.OptionSetDescription("Waiting for pods"),
		progressbar.OptionSpinnerType(14),
		progressbar.OptionSetWriter(os.Stderr),
	)
	defer func() { _ = bar.Finish() }()

	for time.Now().Before(deadline) {
		fn, err := apiClient.GetFunction(ctx, name)
		if err == nil && fn.Status == "Ready" {
			return nil
		}
		_ = bar.Add(1)
		time.Sleep(3 * time.Second)
	}
	return fmt.Errorf("timed out waiting for %s to become ready", name)
}

func packageSource(dir, fnName string) (string, error) {
	ignore := loadIgnorePatterns()

	tmpFile, err := os.CreateTemp("", fnName+"-*.tar.gz")
	if err != nil {
		return "", err
	}
	tmpFile.Close()

	f, err := os.Create(tmpFile.Name())
	if err != nil {
		return "", err
	}
	defer f.Close()

	gw := gzip.NewWriter(f)
	defer gw.Close()
	tw := tar.NewWriter(gw)
	defer tw.Close()

	return tmpFile.Name(), filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		if shouldIgnore(rel, ignore) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if info.IsDir() {
			return nil
		}

		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = rel

		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}

		src, err := os.Open(path)
		if err != nil {
			return err
		}
		defer src.Close()
		_, err = io.Copy(tw, src)
		return err
	})
}

func loadIgnorePatterns() []string {
	defaults := []string{".git", "__pycache__", "node_modules", ".venv", "target", "*.pyc", ".DS_Store", "fn.yaml"}
	data, err := os.ReadFile(".fnignore")
	if err != nil {
		return defaults
	}
	lines := strings.Split(string(data), "\n")
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "#") {
			defaults = append(defaults, l)
		}
	}
	return defaults
}

func shouldIgnore(path string, patterns []string) bool {
	base := filepath.Base(path)
	for _, p := range patterns {
		if matched, _ := filepath.Match(p, base); matched {
			return true
		}
		if matched, _ := filepath.Match(p, path); matched {
			return true
		}
		if base == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

func loadFnYAML(path string) (*fnConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var fn fnConfig
	return &fn, yaml.Unmarshal(data, &fn)
}

func printDryRun(fn *fnConfig, canary int) error {
	fmt.Println()
	fmt.Println(color.YellowString("  DRY RUN — no changes will be made"))
	fmt.Println()
	fmt.Printf("  %-20s %s\n", "Name:", fn.Name)
	fmt.Printf("  %-20s %s\n", "Runtime:", fn.Runtime)
	fmt.Printf("  %-20s %s\n", "Handler:", fn.Handler)
	fmt.Printf("  %-20s %d-%d\n", "Replicas:", fn.Scaling.MinReplicas, fn.Scaling.MaxReplicas)
	fmt.Printf("  %-20s %v\n", "Scale-to-zero:", fn.Scaling.ScaleToZero)
	if canary > 0 {
		fmt.Printf("  %-20s %d%%\n", "Canary weight:", canary)
	}
	fmt.Println()
	return nil
}

func statusColor(s string) string {
	switch s {
	case "Ready":
		return color.GreenString(s)
	case "Deploying", "Building":
		return color.YellowString(s)
	case "Failed", "Error":
		return color.RedString(s)
	default:
		return s
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
