package cmd

import (
	"bytes"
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
	"github.com/terakoya76/shrinkr/internal/report"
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

// Makes the source unreadable after encoding, so that copying it fails midway.
type sourceBreakingCWebP struct {
	cwebpRunner
	src string
}

func (r *sourceBreakingCWebP) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if err := os.Remove(r.src); err != nil {
		return nil, err
	}
	if err := os.Mkdir(r.src, 0o700); err != nil {
		return nil, err
	}
	return r.cwebpRunner.Run(ctx, name, args...)
}

type brokenExiftool struct{}

func (brokenExiftool) LookPath(name string) (string, error) {
	if name == "exiftool" {
		return name, nil
	}
	return "", errors.New("not found")
}

// A killed exiftool leaves its temporary file behind.
func (brokenExiftool) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	_ = os.WriteFile(args[len(args)-1]+"_exiftool_tmp", nil, 0o600)
	return nil, errors.New("broken")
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

func assertContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("%s = %q, want %q", path, got, want)
	}
}

func TestRunFailsInputWhoseOutputBelongsToAnotherFile(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	src, dst := t.TempDir(), t.TempDir()
	for name, width := range map[string]int{"a.HEIC": 40, "a.jpg": 80} {
		if err := writeJPEG(filepath.Join(src, name), width, 20); err != nil {
			t.Fatal(err)
		}
	}
	// An earlier run can have made the output from a.HEIC.
	if err := writeJPEG(filepath.Join(dst, "a.jpg"), 40, 20); err != nil {
		t.Fatal(err)
	}
	reportPath := filepath.Join(t.TempDir(), "report.json")

	for _, run := range []string{"first", "second"} {
		c := RunCmd{Src: src, Dst: dst, Preset: "balanced", Workers: 2, ReportPath: reportPath}
		if err := c.Run(Context{Ctx: context.Background()}); err != nil {
			t.Errorf("%s run: %v", run, err)
		}

		f, err := os.Open(filepath.Join(dst, "a.jpg"))
		if err != nil {
			t.Fatal(err)
		}
		got, err := jpeg.DecodeConfig(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if got.Width != 80 {
			t.Errorf("%s run: output width = %d, want 80 from a.jpg", run, got.Width)
		}
		report, err := os.ReadFile(reportPath)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{`"failed": 1`, "a.jpg has the same output"} {
			if !strings.Contains(string(report), want) {
				t.Errorf("%s run: report = %s, want it to contain %q", run, report, want)
			}
		}
	}
}

func TestRunDryRunShowsWhichInputWillFail(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	for _, name := range []string{"a.HEIC", "a.jpg"} {
		if err := writeJPEG(filepath.Join(src, name), 40, 20); err != nil {
			t.Fatal(err)
		}
	}
	// Unlike a file without permissions, a broken link is unreadable for root too.
	if err := os.Symlink(filepath.Join(src, "missing"), filepath.Join(src, "b.jpg")); err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	stdout := os.Stdout
	t.Cleanup(func() { os.Stdout = stdout })
	os.Stdout = out

	c := RunCmd{Src: src, Dst: dst, Preset: "balanced", DryRun: true}
	if err := c.Run(Context{Ctx: context.Background()}); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(out.Name())
	if err != nil {
		t.Fatal(err)
	}
	for name, wantNote := range map[string]string{
		"a.HEIC": "a.jpg has the same output",
		"a.jpg":  "",
		"b.jpg":  "no such file or directory",
	} {
		_, line, found := strings.Cut(string(got), filepath.Join(src, name)+" -> ")
		if !found {
			t.Fatalf("output = %q, want a line for %s", got, name)
		}
		line, _, _ = strings.Cut(line, "\n")
		if strings.Contains(line, "will fail") != (wantNote != "") || !strings.Contains(line, wantNote) {
			t.Errorf("%s: line ends with %q, want the failure note %q", name, line, wantNote)
		}
	}
	assertMissing(t, filepath.Join(dst, "a.jpg"))
}

func TestRunFailsUnreadableFile(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	src, dst := t.TempDir(), t.TempDir()
	path := filepath.Join(src, "a.jpg")
	if err := writeJPEG(path, 40, 20); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if f, err := os.Open(path); err == nil {
		f.Close()
		t.Skip("this user can read every file")
	}
	earlierOutput := filepath.Join(dst, "a.jpg")
	if err := os.WriteFile(earlierOutput, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	reportPath := filepath.Join(t.TempDir(), "report.json")
	c := RunCmd{Src: src, Dst: dst, Preset: "balanced", Overwrite: true, ReportPath: reportPath}
	if err := c.Run(Context{Ctx: context.Background()}); err == nil {
		t.Error("run succeeded, want an error because every job failed")
	}
	report, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"failed": 1`, `"rel": "a.jpg"`, "permission denied"} {
		if !strings.Contains(string(report), want) {
			t.Errorf("report = %s, want it to contain %q", report, want)
		}
	}
	if got, err := os.ReadFile(earlierOutput); err != nil || string(got) != "old" {
		t.Errorf("output = %q, %v, want the earlier output kept", got, err)
	}
}

func TestRunOverwrite(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	src, dst := t.TempDir(), t.TempDir()
	if err := writeJPEG(filepath.Join(src, "a.jpg"), 80, 20); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dst, "a.jpg")
	if err := os.WriteFile(output, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, overwrite := range []bool{false, true} {
		c := RunCmd{Src: src, Dst: dst, Preset: "balanced", Overwrite: overwrite}
		if err := c.Run(Context{Ctx: context.Background()}); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(output)
		if err != nil {
			t.Fatal(err)
		}
		if replaced := string(got) != "old"; replaced != overwrite {
			t.Errorf("overwrite=%v: output replaced = %v", overwrite, replaced)
		}
	}
}

func TestRunOverwriteKeepsSourceThatIsItsOwnOutput(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	dir := t.TempDir()
	path := filepath.Join(dir, "a.jpg")
	if err := writeJPEG(path, 80, 20); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	reportPath := filepath.Join(t.TempDir(), "report.json")
	c := RunCmd{Src: dir, Dst: dir, Preset: "balanced", Overwrite: true, ReportPath: reportPath}
	if err := c.Run(Context{Ctx: context.Background()}); err != nil {
		t.Errorf("run: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Error("the source changed")
	}
	// A photo too small to compress keeps its bytes even when it is processed.
	report, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(report), `"skipped": 1`) {
		t.Errorf("report = %s, want the source skipped", report)
	}
}

func TestProcessJobHEIC(t *testing.T) {
	preset := config.Preset{ImageMaxEdge: 100, JPEGQuality: 80}

	t.Run("applies the size limit of the preset", func(t *testing.T) {
		job := heicJob(t)
		r := &heifRunner{convert: func(dst string) error { return writeJPEG(dst, 400, 200) }}
		res := processJob(context.Background(), r, job, preset, false)
		if res.Action != report.ActionCompressed {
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
		res := processJob(context.Background(), &heifRunner{}, job, preset, false)
		if res.Action != report.ActionSkipped {
			t.Errorf("action = %v, want skipped", res.Action)
		}
		assertMissing(t, filepath.Dir(job.DstPath))
	})

	t.Run("fails and leaves no files when heif-convert fails", func(t *testing.T) {
		job := heicJob(t)
		r := &heifRunner{convert: func(string) error { return errors.New("broken") }}
		res := processJob(context.Background(), r, job, preset, false)
		if res.Action != report.ActionFailed {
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
		res := processJob(context.Background(), r, job, preset, false)
		if res.Action != report.ActionFailed {
			t.Errorf("action = %v, want failed", res.Action)
		}
		assertMissing(t, job.DstPath)
		assertMissing(t, r.tmpPath)
	})
}

func TestProcessJobKeepsPNGOutputEqualToSource(t *testing.T) {
	src := filepath.Join(t.TempDir(), "a.png")
	if err := os.WriteFile(src, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	job := plan.Job{SrcPath: src, DstPath: filepath.Join(t.TempDir(), "a.png"), Kind: plan.KindPNG, SrcSize: 3}
	// Without oxipng, the output is a plain copy of the source.
	res := processJob(context.Background(), &heifRunner{}, job, config.Preset{}, false)
	if res.Action != report.ActionCompressed {
		t.Fatalf("action = %v, err = %v, want compressed", res.Action, res.Err)
	}
	assertContent(t, job.DstPath, "png")
}

func TestProcessJobWebPAppliesPresetSizeLimit(t *testing.T) {
	job := plan.Job{
		SrcPath: filepath.Join("..", "internal", "image", "testdata", "landscape.webp"),
		DstPath: filepath.Join(t.TempDir(), "a.webp"),
		Kind:    plan.KindWebP,
	}
	r := &cwebpRunner{}
	res := processJob(context.Background(), r, job, config.Preset{ImageMaxEdge: 100, WebPQuality: 80}, false)
	if res.Action != report.ActionCompressed {
		t.Fatalf("action = %v, err = %v", res.Action, res.Err)
	}
	if args := strings.Join(r.args, " "); !strings.Contains(args, "-resize 100 0 ") {
		t.Errorf("cwebp args = %q, want -resize 100 0", args)
	}
}

func TestProcessJobFailsAgainAfterMetadataCopyFailure(t *testing.T) {
	src := filepath.Join(t.TempDir(), "a.jpg")
	if err := writeJPEG(src, 40, 20); err != nil {
		t.Fatal(err)
	}
	job := plan.Job{SrcPath: src, DstPath: filepath.Join(t.TempDir(), "a.jpg"), Kind: plan.KindJPEG}
	for _, run := range []string{"first", "second"} {
		res := processJob(context.Background(), brokenExiftool{}, job, config.Preset{JPEGQuality: 80}, false)
		if res.Action != report.ActionFailed {
			t.Errorf("%s run: action = %v, want failed", run, res.Action)
		}
		assertMissing(t, job.DstPath)
		assertMissing(t, job.DstPath+"_exiftool_tmp")
	}
}

func TestProcessJobReportsOutputLeftAfterMetadataCopyFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can remove files from a read-only directory")
	}
	src := filepath.Join(t.TempDir(), "a.jpg")
	if err := writeJPEG(src, 40, 20); err != nil {
		t.Fatal(err)
	}
	dstDir := t.TempDir()
	dst := filepath.Join(dstDir, "a.jpg")
	if err := os.WriteFile(dst, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dstDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dstDir, 0o700) })

	job := plan.Job{SrcPath: src, DstPath: dst, Kind: plan.KindJPEG}
	res := processJob(context.Background(), brokenExiftool{}, job, config.Preset{JPEGQuality: 80}, false)
	if res.Action != report.ActionFailed {
		t.Fatalf("action = %v, want failed", res.Action)
	}
	for _, want := range []string{"copy metadata", "remove " + dst} {
		if !strings.Contains(res.Err.Error(), want) {
			t.Errorf("err = %q, want it to contain %q", res.Err, want)
		}
	}
}

func TestProcessJobLeavesNoPartialCopyOfOriginal(t *testing.T) {
	src := filepath.Join(t.TempDir(), "a.webp")
	if err := os.WriteFile(src, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	job := plan.Job{SrcPath: src, DstPath: filepath.Join(t.TempDir(), "a.webp"), Kind: plan.KindWebP, SrcSize: 1}
	res := processJob(context.Background(), &sourceBreakingCWebP{src: src}, job, config.Preset{MinSavings: 0.1, WebPQuality: 80}, false)
	if res.Action != report.ActionFailed {
		t.Fatalf("action = %v, want failed", res.Action)
	}
	assertMissing(t, job.DstPath)
	assertMissing(t, job.DstPath+plan.PartialSuffix)
}

func TestProcessJobKeepsNameOfUncompressedOriginal(t *testing.T) {
	keep := config.Preset{JPEGQuality: 80, MinSavings: 0.1}
	compress := config.Preset{JPEGQuality: 80}
	r := &heifRunner{convert: func(dst string) error { return writeJPEG(dst, 40, 20) }}
	run := func(t *testing.T, job plan.Job, p config.Preset, overwrite bool, want report.Action) {
		t.Helper()
		if res := processJob(context.Background(), r, job, p, overwrite); res.Action != want {
			t.Fatalf("action = %v, err = %v, want %v", res.Action, res.Err, want)
		}
	}

	t.Run("next run skips it", func(t *testing.T) {
		job := heicJob(t)
		kept := filepath.Join(filepath.Dir(job.DstPath), "a.heic")
		run(t, job, keep, false, report.ActionCopied)
		assertContent(t, kept, "heic")
		assertMissing(t, job.DstPath)
		run(t, job, keep, false, report.ActionSkipped)
	})

	t.Run("a compressed output replaces it", func(t *testing.T) {
		job := heicJob(t)
		run(t, job, keep, false, report.ActionCopied)
		run(t, job, compress, true, report.ActionCompressed)
		assertMissing(t, filepath.Join(filepath.Dir(job.DstPath), "a.heic"))
	})

	t.Run("a failed forced run does not leave it to be skipped", func(t *testing.T) {
		job := heicJob(t)
		run(t, job, keep, false, report.ActionCopied)
		broken := &heifRunner{convert: func(string) error { return errors.New("broken") }}
		for _, overwrite := range []bool{true, false} {
			if res := processJob(context.Background(), broken, job, keep, overwrite); res.Action != report.ActionFailed {
				t.Errorf("overwrite=%v: action = %v, want failed", overwrite, res.Action)
			}
		}
	})

	t.Run("another file with its name is not changed", func(t *testing.T) {
		broken := &heifRunner{convert: func(string) error { return errors.New("broken") }}
		for _, tc := range []struct {
			name   string
			runner *heifRunner
			preset config.Preset
			want   report.Action
		}{
			{"compressed", r, compress, report.ActionCompressed},
			{"failed", broken, compress, report.ActionFailed},
			{"not compressed enough", r, keep, report.ActionFailed},
		} {
			for _, overwrite := range []bool{false, true} {
				job := heicJob(t)
				other := filepath.Join(filepath.Dir(job.DstPath), "a.heic")
				if err := os.MkdirAll(filepath.Dir(other), 0o700); err != nil {
					t.Fatal(err)
				}
				// The same size as the source, and newer than it.
				if err := os.WriteFile(other, []byte("2019"), 0o600); err != nil {
					t.Fatal(err)
				}
				res := processJob(context.Background(), tc.runner, job, tc.preset, overwrite)
				if res.Action != tc.want {
					t.Errorf("%s, overwrite=%v: action = %v, err = %v, want %v", tc.name, overwrite, res.Action, res.Err, tc.want)
				}
				assertContent(t, other, "2019")
				if tc.want == report.ActionFailed {
					assertMissing(t, job.DstPath)
				}
			}
		}
	})

	t.Run("the partial copy of a killed run is removed", func(t *testing.T) {
		for _, tc := range []struct {
			preset config.Preset
			want   report.Action
		}{
			{keep, report.ActionCopied},
			{compress, report.ActionCompressed},
		} {
			job := heicJob(t)
			kept := filepath.Join(filepath.Dir(job.DstPath), "a.heic")
			if err := os.MkdirAll(filepath.Dir(kept), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(kept+plan.PartialSuffix, []byte("partial"), 0o600); err != nil {
				t.Fatal(err)
			}
			run(t, job, tc.preset, false, tc.want)
			assertMissing(t, kept+plan.PartialSuffix)
			if tc.want == report.ActionCopied {
				assertContent(t, kept, "heic")
			}
		}
	})

	t.Run("a destination that links to the source folder keeps the source", func(t *testing.T) {
		job := heicJob(t)
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(filepath.Dir(job.SrcPath), link); err != nil {
			t.Fatal(err)
		}
		job.DstPath = filepath.Join(link, "a.jpg")
		run(t, job, compress, true, report.ActionCompressed)
		assertContent(t, job.SrcPath, "heic")
		run(t, job, keep, true, report.ActionCompressed)
		assertContent(t, job.SrcPath, "heic")
	})

	t.Run("one folder as source and destination keeps the source", func(t *testing.T) {
		job := heicJob(t)
		job.DstPath = filepath.Join(filepath.Dir(job.SrcPath), "a.jpg")
		run(t, job, keep, false, report.ActionCompressed)
		assertContent(t, job.SrcPath, "heic")
		f, err := os.Open(job.DstPath)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := jpeg.DecodeConfig(f); err != nil {
			t.Errorf("a.jpg is not a JPEG: %v", err)
		}
		run(t, job, keep, false, report.ActionSkipped)
		run(t, job, compress, true, report.ActionCompressed)
		assertContent(t, job.SrcPath, "heic")
	})
}

func TestPublishOriginalWithoutHardLinks(t *testing.T) {
	// A directory cannot be hard-linked, as no file can on FAT.
	tmp := filepath.Join(t.TempDir(), "a.heic"+plan.PartialSuffix)
	if err := os.Mkdir(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "a.heic")
	if err := publishOriginal(tmp, dst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Error(err)
	}
	assertMissing(t, tmp)
}
