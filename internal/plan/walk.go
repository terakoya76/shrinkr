package plan

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"
)

type Job struct {
	SrcPath string
	DstPath string
	RelPath string
	Kind    Kind
	SrcSize int64
	SrcMod  int64
	// OutputTakenBy is the RelPath of the job that writes DstPath when this job must not.
	OutputTakenBy string
	// OutputShared is set on the job that writes DstPath when other jobs name it in OutputTakenBy.
	OutputShared bool
}

type WalkOptions struct {
	Src         string
	Dst         string
	IncludeGlob string
	ExcludeGlob string
}

// Walk enumerates Jobs for every media file under Src, mirroring the tree
// into Dst. Non-media files and dirs matching skip patterns are ignored.
// When several files have the same output, only one job may write it, and the
// others name that job in OutputTakenBy. Files that the globs leave out and
// files that cannot be read get no Job, but they still count here.
func Walk(opts WalkOptions) ([]Job, error) {
	src := filepath.Clean(opts.Src)
	dst := filepath.Clean(opts.Dst)
	var jobs []Job

	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}

		// Skip Google Takeout sidecar JSONs and album metadata.
		base := filepath.Base(path)
		if strings.HasSuffix(base, ".json") || base == "metadata.json" {
			return nil
		}

		kind, unreadable := Classify(path)
		if kind == KindUnknown && unreadable == nil {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		jobs = append(jobs, Job{
			SrcPath: path,
			DstPath: filepath.Join(dst, dstRel(rel, kind)),
			RelPath: rel,
			Kind:    kind,
			SrcSize: info.Size(),
			SrcMod:  info.ModTime().Unix(),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	// These systems ignore case in file names by default, so a.JPG and a.jpg are one output.
	assignOutputs(jobs, runtime.GOOS == "darwin" || runtime.GOOS == "windows")
	// Filtering earlier would hide that a file left out here owns the output of a selected one.
	return selectJobs(jobs, opts)
}

// dstRel replaces the extension when the output format differs from input.
// HEIC/HEIF extensions always become .jpg — either because we transcoded HEIC
// to JPEG, or because the file was misnamed HEIC-with-JPEG-content that we
// re-routed to the JPEG path. Video files always become .mp4.
func dstRel(rel string, kind Kind) string {
	ext := filepath.Ext(rel)
	switch strings.ToLower(ext) {
	case ".heic", ".heif":
		return strings.TrimSuffix(rel, ext) + ".jpg"
	}
	if kind == KindVideo {
		if strings.EqualFold(ext, ".mp4") {
			return rel
		}
		return strings.TrimSuffix(rel, ext) + ".mp4"
	}
	return rel
}

// A file that keeps its name goes first, because the converter for the other
// one may be missing, and then neither would have an output.
func assignOutputs(jobs []Job, ignoreCase bool) {
	owners := map[string]*Job{}
	for _, keepsName := range []bool{true, false} {
		for i := range jobs {
			job := &jobs[i]
			if (filepath.Base(job.SrcPath) == filepath.Base(job.DstPath)) != keepsName {
				continue
			}
			output := job.DstPath
			if ignoreCase {
				output = strings.ToLower(output)
			}
			if owner, taken := owners[output]; taken {
				job.OutputTakenBy = owner.RelPath
				owner.OutputShared = true
			} else {
				owners[output] = job
			}
		}
	}
}

func selectJobs(jobs []Job, opts WalkOptions) ([]Job, error) {
	var selected []Job
	for _, job := range jobs {
		if job.Kind == KindUnknown {
			continue
		}
		name := filepath.Base(job.SrcPath)
		if opts.IncludeGlob != "" {
			ok, err := filepath.Match(opts.IncludeGlob, name)
			if err != nil {
				return nil, fmt.Errorf("bad include glob: %w", err)
			}
			if !ok {
				continue
			}
		}
		if opts.ExcludeGlob != "" {
			ok, err := filepath.Match(opts.ExcludeGlob, name)
			if err != nil {
				return nil, fmt.Errorf("bad exclude glob: %w", err)
			}
			if ok {
				continue
			}
		}
		selected = append(selected, job)
	}
	return selected, nil
}
