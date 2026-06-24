package builder

import (
	"strings"
	"testing"
)

func TestRuntimeTemplate(t *testing.T) {
	tests := []struct {
		name        string
		runtime     string
		handler     string
		port        int
		wantErr     bool
		contains    []string
		notContains []string
	}{
		{
			name:     "python3.11",
			runtime:  "python3.11",
			handler:  "app.handler",
			port:     8080,
			wantErr:  false,
			contains: []string{"FROM python:3.11-slim", "FN_HANDLER=app.handler", "PORT=8080", "uvicorn"},
		},
		{
			name:     "python3.12",
			runtime:  "python3.12",
			handler:  "main.handler",
			port:     9000,
			wantErr:  false,
			contains: []string{"FROM python:3.12-slim", "FN_HANDLER=main.handler", "PORT=9000"},
		},
		{
			name:     "nodejs18",
			runtime:  "nodejs18",
			handler:  "index.js",
			port:     8080,
			wantErr:  false,
			contains: []string{"FROM node:18-alpine", "PORT=8080", "npm ci", "CMD [\"node\", \"index.js\"]"},
		},
		{
			name:     "nodejs20",
			runtime:  "nodejs20",
			handler:  "server.js",
			port:     3000,
			wantErr:  false,
			contains: []string{"FROM node:20-alpine", "PORT=3000", "CMD [\"node\", \"index.js\"]"},
		},
		{
			name:     "go1.21",
			runtime:  "go1.21",
			handler:  "main",
			port:     8080,
			wantErr:  false,
			contains: []string{"FROM golang:1.21-alpine", "go build", "PORT=8080", "gcr.io/distroless/static-debian12:nonroot"},
		},
		{
			name:     "go1.22",
			runtime:  "go1.22",
			handler:  "cmd/server",
			port:     8000,
			wantErr:  false,
			contains: []string{"FROM golang:1.22-alpine", "PORT=8000"},
		},
		{
			name:     "java17",
			runtime:  "java17",
			handler:  "com.example.Handler",
			port:     8080,
			wantErr:  false,
			contains: []string{"eclipse-temurin:17", "mvn package", "PORT=8080"},
		},
		{
			name:     "java21",
			runtime:  "java21",
			handler:  "io.kubefn.Handler",
			port:     9090,
			wantErr:  false,
			contains: []string{"eclipse-temurin:21", "PORT=9090"},
		},
		{
			name:     "ruby3.2",
			runtime:  "ruby3.2",
			handler:  "app.rb",
			port:     8080,
			wantErr:  false,
			contains: []string{"FROM ruby:3.2-slim", "bundle install", "puma", "PORT=8080"},
		},
		{
			name:     "rust",
			runtime:  "rust1.85",
			handler:  "hello-rust",
			port:     8080,
			wantErr:  false,
			contains: []string{"FROM rust:", "cargo build --release", "PORT=8080", "gcr.io/distroless/static-debian12:nonroot"},
		},
		{
			name:     "default port",
			runtime:  "python3.11",
			handler:  "app.handler",
			port:     0,
			wantErr:  false,
			contains: []string{"PORT=8080"},
		},
		{
			name:     "unsupported runtime",
			runtime:  "php8.2",
			handler:  "index.php",
			port:     8080,
			wantErr:  true,
			contains: nil,
		},
		{
			name:     "invalid runtime",
			runtime:  "",
			handler:  "app.handler",
			port:     8080,
			wantErr:  true,
			contains: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := RuntimeTemplate(tt.runtime, tt.handler, tt.port)
			if (err != nil) != tt.wantErr {
				t.Errorf("RuntimeTemplate() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if tt.wantErr {
				return
			}

			for _, want := range tt.contains {
				if !strings.Contains(got, want) {
					t.Errorf("RuntimeTemplate() missing expected string %q\nGot:\n%s", want, got)
				}
			}

			for _, notWant := range tt.notContains {
				if strings.Contains(got, notWant) {
					t.Errorf("RuntimeTemplate() contains unexpected string %q\nGot:\n%s", notWant, got)
				}
			}
		})
	}
}

func TestRuntimeTemplateValidDockerfile(t *testing.T) {
	runtimes := []string{
		"python3.11", "python3.12",
		"nodejs18", "nodejs20",
		"go1.21", "go1.22",
		"java17", "java21",
		"ruby3.2",
		"rust1.85",
	}

	for _, runtime := range runtimes {
		t.Run(runtime, func(t *testing.T) {
			dockerfile, err := RuntimeTemplate(runtime, "handler", 8080)
			if err != nil {
				t.Fatalf("RuntimeTemplate(%q) unexpected error: %v", runtime, err)
			}

			// Basic Dockerfile validation
			if !strings.HasPrefix(dockerfile, "FROM ") {
				t.Errorf("Dockerfile must start with FROM, got: %s", dockerfile[:50])
			}

			// Must have WORKDIR
			if !strings.Contains(dockerfile, "WORKDIR") {
				t.Errorf("Dockerfile must contain WORKDIR")
			}

			// Must have either CMD or ENTRYPOINT
			if !strings.Contains(dockerfile, "CMD") && !strings.Contains(dockerfile, "ENTRYPOINT") {
				t.Errorf("Dockerfile must contain CMD or ENTRYPOINT")
			}

			// Must set PORT env var
			if !strings.Contains(dockerfile, "PORT=8080") && !strings.Contains(dockerfile, "ENV PORT") {
				t.Errorf("Dockerfile must set PORT environment variable")
			}
		})
	}
}

func TestPythonHandlerParsing(t *testing.T) {
	tests := []struct {
		handler  string
		wantMod  string
		wantFunc string
	}{
		{"app.handler", "app", "handler"},
		{"main.main", "main", "main"},
		{"mymodule.subfunc", "mymodule", "subfunc"},
	}

	for _, tt := range tests {
		t.Run(tt.handler, func(t *testing.T) {
			dockerfile, err := RuntimeTemplate("python3.11", tt.handler, 8080)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			// Verify handler is in the FN_HANDLER env var
			expectedEnv := "FN_HANDLER=" + tt.handler
			if !strings.Contains(dockerfile, expectedEnv) {
				t.Errorf("Dockerfile should contain %q, got:\n%s", expectedEnv, dockerfile)
			}
		})
	}
}

func TestGoHandlerPathHandling(t *testing.T) {
	tests := []struct {
		name     string
		handler  string
		contains []string
	}{
		{
			name:     "simple main",
			handler:  "main",
			contains: []string{"go build", "-o /app/fn", "."},
		},
		{
			name:     "any handler path",
			handler:  "cmd/server",
			contains: []string{"go build", "-o /app/fn", "."}, // Always builds current directory
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dockerfile, err := RuntimeTemplate("go1.22", tt.handler, 8080)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			for _, want := range tt.contains {
				if !strings.Contains(dockerfile, want) {
					t.Errorf("Dockerfile missing %q", want)
				}
			}
		})
	}
}

func TestRustBinaryName(t *testing.T) {
	binaryName := "my-rust-fn"
	dockerfile, err := RuntimeTemplate("rust1.85", binaryName, 8080)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify binary name is used in COPY and ENTRYPOINT
	expectedCopy := "COPY --from=builder /app/target/release/" + binaryName
	if !strings.Contains(dockerfile, expectedCopy) {
		t.Errorf("Dockerfile should copy binary %q", binaryName)
	}

	// Rust uses ENTRYPOINT not CMD
	if !strings.Contains(dockerfile, "ENTRYPOINT") {
		t.Error("Dockerfile should have ENTRYPOINT")
	}
}

func TestJavaMainClass(t *testing.T) {
	mainClass := "com.example.MyHandler"
	dockerfile, err := RuntimeTemplate("java21", mainClass, 8080)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Java doesn't use handler in Dockerfile directly, but verify it generates valid structure
	if !strings.Contains(dockerfile, "mvn package") {
		t.Error("Java Dockerfile should contain Maven build")
	}

	// Java uses sh -c wrapper with ENTRYPOINT
	if !strings.Contains(dockerfile, "java") || !strings.Contains(dockerfile, "app.jar") {
		t.Error("Java Dockerfile should run JAR file")
	}
}
