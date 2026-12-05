// Command generate builds the Linux worker executables for embedding.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	root, err := projectRoot()
	if err != nil {
		return err
	}
	assetsDir := filepath.Join(root, "internal", "workerassets", "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		return fmt.Errorf("create worker assets directory: %w", err)
	}
	for _, arch := range []string{"amd64", "arm64"} {
		if err := build(root, assetsDir, arch); err != nil {
			return err
		}
	}
	return nil
}

func projectRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("locate project root: %w", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			if _, err := os.Stat(filepath.Join(dir, "worker", "go.mod")); err == nil {
				return dir, nil
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("cannot find project root containing go.mod and worker/go.mod")
		}
		dir = parent
	}
}

func build(root, assetsDir, arch string) error {
	file, err := os.CreateTemp(assetsDir, ".worker-*")
	if err != nil {
		return fmt.Errorf("create temporary worker binary: %w", err)
	}
	temp := file.Name()
	defer os.Remove(temp)
	if err := file.Close(); err != nil {
		return fmt.Errorf("close temporary worker binary: %w", err)
	}

	cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-buildid=", "-o", temp, "./cmd/svm-worker")
	cmd.Dir = filepath.Join(root, "worker")
	cmd.Env = workerEnv(arch)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("build worker linux/%s: %w", arch, err)
	}
	output := filepath.Join(assetsDir, "svm-worker-linux-"+arch)
	if err := os.Rename(temp, output); err != nil {
		return fmt.Errorf("publish worker linux/%s: %w", arch, err)
	}
	return nil
}

func workerEnv(arch string) []string {
	env := make([]string, 0, len(os.Environ())+5)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "GOOS", "GOARCH", "CGO_ENABLED", "GOAMD64", "GOARM64":
			continue
		}
		env = append(env, entry)
	}
	return append(env, "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0", "GOAMD64=v1", "GOARM64=v8.0")
}
