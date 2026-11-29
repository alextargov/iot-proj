package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalRunScriptsUseWholeCommandPackage(t *testing.T) {
	for _, script := range []struct {
		path     string
		commands []string
	}{
		{
			path:     "run.sh",
			commands: []string{"go build -v -o main ./cmd/orchestrator"},
		},
		{
			path: "hack/run.sh",
			commands: []string{
				`go build -o "${ROOT_PATH}/../main" "${ROOT_PATH}/../cmd/${COMPONENT}"`,
				`go run "${ROOT_PATH}/../cmd/${COMPONENT}"`,
			},
		},
	} {
		t.Run(script.path, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", script.path))
			if err != nil {
				t.Fatal(err)
			}
			text := string(data)
			for _, line := range strings.Split(text, "\n") {
				if (strings.Contains(line, "go build ") || strings.Contains(line, "go run ")) && strings.Contains(line, "/main.go") {
					t.Errorf("building main.go alone excludes companion command source files: %s", strings.TrimSpace(line))
				}
			}
			for _, command := range script.commands {
				if !strings.Contains(text, command+"\n") {
					t.Errorf("missing package build/run command: %s", command)
				}
			}
		})
	}
}
