package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDockerMakeUsesRepositoryContextFromAnyDirectory(t *testing.T) {
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make required to validate Docker build recipe")
	}
	component, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(filepath.Dir(component))
	makefile := filepath.Join(component, "Makefile")
	for _, directory := range []string{component, t.TempDir()} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		cmd := exec.CommandContext(ctx, "make", "-n", "-f", makefile, "build", "REGISTRY=example.invalid/team", "IMAGE_NAME=orchestrator", "TAG=test", "PLATFORM=linux/arm64")
		cmd.Dir = directory
		out, err := cmd.CombinedOutput()
		cancel()
		if err != nil {
			t.Fatalf("dry-run build failed: %v\n%s", err, out)
		}
		for _, part := range []string{"docker build --platform linux/arm64", `-f "` + filepath.Join(component, "Dockerfile") + `"`, `-t "example.invalid/team/orchestrator:test"`, `"` + root + `"`} {
			if !strings.Contains(string(out), part) {
				t.Fatalf("build recipe lost required context/flags %q:\n%s", part, out)
			}
		}
	}
}

func TestDockerfileIncludesLocalControllerAndWholeCommandPackage(t *testing.T) {
	component, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(component, "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, part := range []string{"COPY components/controller/go.mod components/controller/go.sum ../controller/", "COPY components/controller ../controller", "COPY components/orchestrator .", "GOOS=$TARGETOS GOARCH=$TARGETARCH", "./cmd/orchestrator"} {
		if !strings.Contains(text, part) {
			t.Fatalf("missing Docker build dependency/package contract: %s", part)
		}
	}
	if strings.Contains(text, "./cmd/orchestrator/main.go") {
		t.Fatal("building main.go alone excludes companion command source files")
	}
}
