package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/schollz/progressbar/v3"

	"github.com/terakoya76/shrinkr/internal/config"
	"github.com/terakoya76/shrinkr/internal/extcmd"
	"github.com/terakoya76/shrinkr/internal/image"
	"github.com/terakoya76/shrinkr/internal/plan"
	"github.com/terakoya76/shrinkr/internal/report"
	"github.com/terakoya76/shrinkr/internal/video"
	"github.com/terakoya76/shrinkr/internal/worker"
)

type RunCmd struct {
	Src            string  `arg:"" help:"Source directory (Takeout album)."`
	Dst            string  `arg:"" help:"Destination directory for compressed output."`
	Preset         string  `default:"balanced" help:"Preset name (balanced/aggressive/conservative)."`
	Config         string  `help:"Path to YAML config file overlaid on the preset."`
	Workers        int     `default:"0" help:"Concurrent jobs (0 = NumCPU)."`
	DryRun         bool    `help:"Plan and report but do not write output."`
	MinSavings     float64 `default:"0" help:"Skip write if savings ratio is below this (0-1)."`
	ImageMaxEdge   int     `default:"0" help:"Long-edge cap for JPEG, HEIC, and WebP (0 = preset). PNGs keep their size."`
	VideoMaxHeight int     `default:"0" help:"Height cap for videos (0 = preset)."`
	JPEGQuality    int     `default:"0" help:"JPEG quality (0 = preset)."`
	WebPQuality    int     `name:"webp-quality" default:"0" help:"WebP quality (0 = preset)."`
	VideoCRF       int     `default:"0" help:"H.264 CRF (0 = preset)."`
	ReportPath     string  `name:"report" help:"Path to write JSON summary."`
	Overwrite      bool    `help:"Overwrite existing outputs even if they look current."`
	IncludeGlob    string  `help:"Only process filenames matching this glob."`
	ExcludeGlob    string  `help:"Skip filenames matching this glob."`
}

func (c *RunCmd) Run(ctx Context) error {
	presets, err := config.LoadPresets()
	if err != nil {
		return err
	}
	preset, ok := presets[c.Preset]
	if !ok {
		return fmt.Errorf("unknown preset %q", c.Preset)
	}
	merged, err := config.Merge(preset, c.Config, config.Overrides{
		ImageMaxEdge:   c.ImageMaxEdge,
		JPEGQuality:    c.JPEGQuality,
		WebPQuality:    c.WebPQuality,
		VideoMaxHeight: c.VideoMaxHeight,
		VideoCRF:       c.VideoCRF,
		MinSavings:     c.MinSavings,
	})
	if err != nil {
		return err
	}

	jobs, err := plan.Walk(plan.WalkOptions{
		Src:         c.Src,
		Dst:         c.Dst,
		IncludeGlob: c.IncludeGlob,
		ExcludeGlob: c.ExcludeGlob,
	})
	if err != nil {
		return fmt.Errorf("walk: %w", err)
	}
	if len(jobs) == 0 {
		fmt.Println("no media files found under", c.Src)
		return nil
	}

	fmt.Printf("shrinkr: %d jobs, preset=%s, workers=%d, dry-run=%v\n",
		len(jobs), c.Preset, effectiveWorkers(c.Workers), c.DryRun)

	if c.DryRun {
		for _, j := range jobs {
			note := ""
			if err := blocker(j); err != nil {
				note = fmt.Sprintf("  (will fail: %v)", err)
			}
			fmt.Printf("  %s  %s -> %s%s\n", j.Kind, j.SrcPath, j.DstPath, note)
		}
		return nil
	}

	r := extcmd.Exec{}
	rec := report.New()
	bar := progressbar.NewOptions(len(jobs),
		progressbar.OptionSetDescription("compressing"),
		progressbar.OptionShowCount(),
		progressbar.OptionShowIts(),
	)

	handler := func(hctx context.Context, job plan.Job) report.Result {
		return processJob(hctx, r, job, merged, c.Overwrite)
	}
	worker.Run(ctx.Ctx, jobs, effectiveWorkers(c.Workers), handler, func(res report.Result) {
		rec.Add(res)
		_ = bar.Add(1)
	})
	_ = bar.Finish()
	fmt.Println()

	if c.ReportPath != "" {
		if err := rec.WriteJSON(c.ReportPath); err != nil {
			return fmt.Errorf("write report: %w", err)
		}
	}
	rec.WriteHuman(os.Stdout)

	s := rec.Summary()
	if s.TotalJobs > 0 && s.Failed == s.TotalJobs {
		return fmt.Errorf("all %d jobs failed", s.Failed)
	}
	return nil
}

func effectiveWorkers(n int) int {
	if n > 0 {
		return n
	}
	return runtime.NumCPU()
}

func blocker(job plan.Job) error {
	if job.Unreadable != nil {
		return job.Unreadable
	}
	if job.OutputTakenBy != "" {
		return fmt.Errorf("%s has the same output; rename this file and run again", job.OutputTakenBy)
	}
	return nil
}

func processJob(ctx context.Context, r extcmd.Runner, job plan.Job, p config.Preset, overwrite bool) report.Result {
	if err := blocker(job); err != nil {
		return report.Result{Job: job, Action: report.ActionFailed, Err: err}
	}
	// A killed run leaves its partial copy. If this fails, a new copy fails too.
	_ = os.Remove(job.OriginalPath() + plan.PartialSuffix)
	if plan.ShouldSkip(job, overwrite) {
		return report.Result{Job: job, Action: report.ActionSkipped, Reason: "output current"}
	}
	var err error
	switch job.Kind {
	case plan.KindJPEG:
		err = image.EncodeJPEG(ctx, r, job.SrcPath, job.DstPath, image.JPEGOptions{
			MaxEdge: p.ImageMaxEdge, Quality: p.JPEGQuality,
		})
	case plan.KindPNG:
		err = image.OptimizePNG(ctx, r, job.SrcPath, job.DstPath)
	case plan.KindHEIC:
		err = encodeHEICToJPEG(ctx, r, job, image.JPEGOptions{
			MaxEdge: p.ImageMaxEdge, Quality: p.JPEGQuality,
		})
	case plan.KindWebP:
		err = image.EncodeWebP(ctx, r, job.SrcPath, job.DstPath, image.WebPOptions{
			MaxEdge: p.ImageMaxEdge, Quality: p.WebPQuality,
		})
	case plan.KindVideo:
		err = video.Encode(ctx, r, job.SrcPath, job.DstPath, video.Options{
			MaxHeight: p.VideoMaxHeight, CRF: p.VideoCRF,
		})
	}
	if err != nil {
		if errors.Is(err, image.ErrNoCWebP) ||
			errors.Is(err, image.ErrNoHEIFConvert) ||
			errors.Is(err, video.ErrNoFFmpeg) {
			return report.Result{Job: job, Action: report.ActionSkipped, Reason: err.Error()}
		}
		err = errors.Join(err, removeOldOriginal(job))
		_ = os.Remove(job.DstPath)
		return report.Result{Job: job, Action: report.ActionFailed, Err: err}
	}
	if err := removeOldOriginal(job); err != nil {
		err = errors.Join(err, os.Remove(job.DstPath))
		return report.Result{Job: job, Action: report.ActionFailed, Err: err}
	}
	if err := image.CopyMetadata(ctx, r, job.SrcPath, job.DstPath); err != nil {
		// A leftover output would count as done on the next run and hide the missing metadata.
		err = errors.Join(fmt.Errorf("copy metadata: %w", err), os.Remove(job.DstPath))
		return report.Result{Job: job, Action: report.ActionFailed, Err: err}
	}
	dstInfo, statErr := os.Stat(job.DstPath)
	if statErr != nil {
		return report.Result{Job: job, Action: report.ActionFailed, Err: statErr}
	}
	dstSize := dstInfo.Size()

	if job.SrcSize > 0 && p.MinSavings > 0 {
		saved := float64(job.SrcSize-dstSize) / float64(job.SrcSize)
		if saved < p.MinSavings {
			reason := fmt.Sprintf("savings %.1f%% below threshold", saved*100)
			isSource, err := job.OriginalIsSource()
			if err != nil {
				err = errors.Join(err, os.Remove(job.DstPath))
				return report.Result{Job: job, Action: report.ActionFailed, Err: err}
			}
			if isSource {
				// Without an output, every run would encode this file again.
				return report.Result{
					Job: job, Action: report.ActionCompressed, DstSize: dstSize,
					Reason: reason + "; the original is in the same folder",
				}
			}
			if err := keepOriginal(job); err != nil {
				return report.Result{Job: job, Action: report.ActionFailed, Err: err}
			}
			return report.Result{
				Job: job, Action: report.ActionCopied, DstSize: job.SrcSize,
				Reason: reason + "; kept original",
			}
		}
	}
	return report.Result{Job: job, Action: report.ActionCompressed, DstSize: dstSize}
}

// Google Photos handles JPEG identically to HEIC for timeline placement as long
// as EXIF DateTimeOriginal is preserved.
func encodeHEICToJPEG(ctx context.Context, r extcmd.Runner, job plan.Job, opts image.JPEGOptions) error {
	decoded, err := image.DecodeHEIC(ctx, r, job.SrcPath, filepath.Dir(job.DstPath))
	if err != nil {
		return err
	}
	defer os.Remove(decoded)
	return image.EncodeJPEG(ctx, r, decoded, job.DstPath, opts)
}

// An original kept by an earlier run would count as done after a failure, and
// would be a second copy of the photo after a success.
func removeOldOriginal(job plan.Job) error {
	isCopy, err := job.HasOriginalCopy()
	if err == nil && isCopy {
		err = os.Remove(job.OriginalPath())
	}
	if err != nil {
		return fmt.Errorf("remove old original: %w", err)
	}
	return nil
}

func keepOriginal(job plan.Job) error {
	if err := os.Remove(job.DstPath); err != nil {
		return err
	}
	return copyOriginal(job.SrcPath, job.OriginalPath())
}

// A killed run must not leave a partial copy under the final name. A later run
// could not tell it from another photo, and would fail each time.
func copyOriginal(src, dst string) error {
	sf, err := os.Open(src)
	if err != nil {
		return err
	}
	defer sf.Close()
	tmp := dst + plan.PartialSuffix
	df, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return err
	}
	_, err = io.Copy(df, sf)
	if err == nil {
		// Without it, a power loss can leave the final name on missing data.
		err = df.Sync()
	}
	err = errors.Join(err, df.Close())
	if err == nil {
		err = publishOriginal(tmp, dst)
	}
	if err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	return nil
}

// The file that is already at dst can be the only copy of another photo.
// Link never replaces it, but Rename does.
func publishOriginal(tmp, dst string) error {
	if err := os.Link(tmp, dst); err == nil {
		return os.Remove(tmp)
	}
	_, err := os.Lstat(dst)
	if errors.Is(err, os.ErrNotExist) {
		// Some file systems, such as FAT, have no hard links.
		return os.Rename(tmp, dst)
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%s is not a copy of this file; move it away and run again", dst)
}
