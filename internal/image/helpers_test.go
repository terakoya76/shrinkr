package image

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type fakeRunner struct {
	installed string
	run       func(args []string) ([]byte, error)
	args      []string
}

func (r *fakeRunner) LookPath(name string) (string, error) {
	if name != r.installed {
		return "", errors.New("not found")
	}
	return name, nil
}

func (r *fakeRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	if name != r.installed {
		return nil, fmt.Errorf("ran %q, but only %q is installed", name, r.installed)
	}
	r.args = args
	if r.run == nil {
		return nil, nil
	}
	return r.run(args)
}

const failureOutput = "bad input"

func failingRunner(tool string) *fakeRunner {
	return &fakeRunner{installed: tool, run: func([]string) ([]byte, error) {
		return []byte(failureOutput), errors.New("exit status 1")
	}}
}

func assertShowsFailureOutput(t *testing.T, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), failureOutput) {
		t.Errorf("error %v does not show the output of the failed tool", err)
	}
}

func useTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	return dir
}

func assertEmptyDir(t *testing.T, dir string) {
	t.Helper()
	left, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(left) > 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
}

func assertFlag(t *testing.T, args []string, flag, value string) {
	t.Helper()
	if got := flagValue(t, args, flag); got != value {
		t.Errorf("ran with %s %s, want %s: %v", flag, got, value, args)
	}
}

func flagValue(t *testing.T, args []string, flag string) string {
	t.Helper()
	i := slices.Index(args, flag)
	if i < 0 || i+1 == len(args) {
		t.Fatalf("ran without a value for %s: %v", flag, args)
	}
	return args[i+1]
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}
