package cmd

import (
	"context"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/terakoya76/shrinkr/internal/config"
	"github.com/terakoya76/shrinkr/internal/plan"
	"github.com/terakoya76/shrinkr/internal/worker"
)

type heifRunner struct {
	convert func(dst string) error
	tmpPath string
}

func (r *heifRunner) LookPath(name string) (string, error) {
	if name == "heif-convert" && r.convert != nil {
		return name, nil
	}
	return "", errors.New("not found")
}

func (r *heifRunner) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	r.tmpPath = args[len(args)-1]
	return nil, r.convert(r.tmpPath)
}

type cwebpRunner struct{ args []string }

func (r *cwebpRunner) LookPath(name string) (string, error) {
	if name == "cwebp" {
		return name, nil
	}
	return "", errors.New("not found")
}

func (r *cwebpRunner) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	r.args = args
	return nil, os.WriteFile(args[len(args)-1], []byte("webp"), 0o600)
}

func writeJPEG(path string, width, height int) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return jpeg.Encode(f, image.NewRGBA(image.Rect(0, 0, width, height)), nil)
}

func heicJob(t *testing.T) plan.Job {
	t.Helper()
	src := filepath.Join(t.TempDir(), "a.heic")
	if err := os.WriteFile(src, []byte("heic"), 0o600); err != nil {
		t.Fatal(err)
	}
	return plan.Job{SrcPath: src, DstPath: filepath.Join(t.TempDir(), "album", "a.jpg"), Kind: plan.KindHEIC, SrcSize: 4}
}

func assertMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("%s still exists", path)
	}
}

func TestProcessJobHEIC(t *testing.T) {
	preset := config.Preset{ImageMaxEdge: 100, JPEGQuality: 80}

	t.Run("applies the size limit of the preset", func(t *testing.T) {
		job := heicJob(t)
		r := &heifRunner{convert: func(dst string) error { return writeJPEG(dst, 400, 200) }}
		res := processJob(context.Background(), r, job, preset)
		if res.Action != worker.ActionCompressed {
			t.Fatalf("action = %v, err = %v", res.Action, res.Err)
		}
		f, err := os.Open(job.DstPath)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		got, err := jpeg.DecodeConfig(f)
		if err != nil {
			t.Fatal(err)
		}
		if got.Width != 100 || got.Height != 50 {
			t.Errorf("size = %dx%d, want 100x50", got.Width, got.Height)
		}
		assertMissing(t, r.tmpPath)
	})

	t.Run("skips the file without heif-convert", func(t *testing.T) {
		job := heicJob(t)
		res := processJob(context.Background(), &heifRunner{}, job, preset)
		if res.Action != worker.ActionSkipped {
			t.Errorf("action = %v, want skipped", res.Action)
		}
		assertMissing(t, filepath.Dir(job.DstPath))
	})

	t.Run("fails and leaves no files when heif-convert fails", func(t *testing.T) {
		job := heicJob(t)
		r := &heifRunner{convert: func(string) error { return errors.New("broken") }}
		res := processJob(context.Background(), r, job, preset)
		if res.Action != worker.ActionFailed {
			t.Errorf("action = %v, want failed", res.Action)
		}
		assertMissing(t, job.DstPath)
		assertMissing(t, r.tmpPath)
		if _, err := os.Stat(filepath.Dir(job.DstPath)); err != nil {
			t.Errorf("output directory: %v", err)
		}
	})

	t.Run("fails and leaves no files when the decoded photo is unreadable", func(t *testing.T) {
		job := heicJob(t)
		r := &heifRunner{convert: func(dst string) error { return os.WriteFile(dst, []byte("broken"), 0o600) }}
		res := processJob(context.Background(), r, job, preset)
		if res.Action != worker.ActionFailed {
			t.Errorf("action = %v, want failed", res.Action)
		}
		assertMissing(t, job.DstPath)
		assertMissing(t, r.tmpPath)
	})
}

func TestProcessJobWebPAppliesPresetSizeLimit(t *testing.T) {
	job := plan.Job{
		SrcPath: filepath.Join("..", "internal", "image", "testdata", "landscape.webp"),
		DstPath: filepath.Join(t.TempDir(), "a.webp"),
		Kind:    plan.KindWebP,
	}
	r := &cwebpRunner{}
	res := processJob(context.Background(), r, job, config.Preset{ImageMaxEdge: 100, WebPQuality: 80})
	if res.Action != worker.ActionCompressed {
		t.Fatalf("action = %v, err = %v", res.Action, res.Err)
	}
	if args := strings.Join(r.args, " "); !strings.Contains(args, "-resize 100 0 ") {
		t.Errorf("cwebp args = %q, want -resize 100 0", args)
	}
}
