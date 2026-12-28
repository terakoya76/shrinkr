package image

import (
	"context"
	"path/filepath"
	"testing"
)

func TestOptimizePNG(t *testing.T) {
	cases := []struct {
		name   string
		runner *fakeRunner
		want   string
	}{
		{"copies the file when oxipng is missing", &fakeRunner{}, "original"},
		{"optimizes the copy", &fakeRunner{installed: "oxipng", run: func(args []string) ([]byte, error) {
			writeFile(t, args[len(args)-1], "optimized")
			return nil, nil
		}}, "optimized"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := filepath.Join(t.TempDir(), "src.png")
			writeFile(t, src, "original")
			dst := filepath.Join(t.TempDir(), "new", "out.png")
			if err := OptimizePNG(context.Background(), c.runner, src, dst); err != nil {
				t.Fatal(err)
			}
			if got := readFile(t, dst); got != c.want {
				t.Errorf("dst holds %q, want %q", got, c.want)
			}
			if got := readFile(t, src); got != "original" {
				t.Errorf("src changed to %q", got)
			}
			if c.runner.installed != "" {
				assertFlag(t, c.runner.args, "-o", "4")
				assertFlag(t, c.runner.args, "--strip", "safe")
			}
		})
	}
}

func TestOptimizePNGReportsFailure(t *testing.T) {
	src := filepath.Join(t.TempDir(), "src.png")
	writeFile(t, src, "original")
	err := OptimizePNG(context.Background(), failingRunner("oxipng"), src, filepath.Join(t.TempDir(), "out.png"))
	assertShowsFailureOutput(t, err)
}
