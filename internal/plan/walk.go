package plan

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// PartialSuffix ends the name of a copy of an original that is not complete.
// Walk ignores such files, and the next run of the same job removes them.
const PartialSuffix = ".shrinkr-tmp"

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
	// Unreadable is the error from reading the file. Its Kind is then unknown, and it cannot be processed.
	Unreadable error
}

// OriginalPath returns where to write the source when it is kept uncompressed.
// A HEIC or video keeps its own name, because DstPath has the extension of the
// converted format. Every other kind goes to DstPath, and so does a video named
// .jpg, because a HEIC next to it can have that name as its output.
func (j Job) OriginalPath() string {
	name := filepath.Base(j.SrcPath)
	if (j.Kind == KindHEIC || j.Kind == KindVideo) && !strings.EqualFold(filepath.Ext(name), ".jpg") {
		return filepath.Join(filepath.Dir(j.DstPath), name)
	}
	return j.DstPath
}

// OriginalIsSource reports whether OriginalPath is the source file itself, as
// when one folder is source and destination. It must then not be written or removed.
// After an error the answer is unknown, so the same limit applies.
func (j Job) OriginalIsSource() (bool, error) {
	src, err := os.Stat(j.SrcPath)
	if err != nil {
		return false, err
	}
	original, err := os.Stat(j.OriginalPath())
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return os.SameFile(src, original), nil
}

// HasOriginalCopy reports whether OriginalPath, under a name other than DstPath,
// holds a copy of the source. A file with other content there is not from this
// source, or is from an older version of it, and must not be changed.
func (j Job) HasOriginalCopy() (bool, error) {
	if j.OriginalPath() == j.DstPath {
		return false, nil
	}
	if isSource, err := j.OriginalIsSource(); err != nil || isSource {
		return false, err
	}
	return sameContent(j.SrcPath, j.OriginalPath())
}

func sameContent(src, other string) (bool, error) {
	otherInfo, err := os.Stat(other)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	srcInfo, err := os.Stat(src)
	if err != nil {
		return false, err
	}
	if !otherInfo.Mode().IsRegular() || srcInfo.Size() != otherInfo.Size() {
		return false, nil
	}
	sf, err := os.Open(src)
	if err != nil {
		return false, err
	}
	defer sf.Close()
	of, err := os.Open(other)
	if err != nil {
		return false, err
	}
	defer of.Close()

	srcBuf, otherBuf := make([]byte, 64*1024), make([]byte, 64*1024)
	for {
		n, srcErr := io.ReadFull(sf, srcBuf)
		m, otherErr := io.ReadFull(of, otherBuf)
		for _, err := range []error{srcErr, otherErr} {
			if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
				return false, err
			}
		}
		if !bytes.Equal(srcBuf[:n], otherBuf[:m]) {
			return false, nil
		}
		if srcErr != nil {
			return true, nil
		}
	}
}

type WalkOptions struct {
	Src         string
	Dst         string
	IncludeGlob string
	ExcludeGlob string
}

// Walk enumerates Jobs for every media file under Src, mirroring the tree
// into Dst. Non-media files and dirs matching skip patterns are ignored.
// A file that cannot be read may be a photo, so it gets a Job with Unreadable set.
// When several files have the same output, only one job may write it, and the
// others name that job in OutputTakenBy. Files that the globs leave out get no
// Job, but they still count here.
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
		if strings.HasSuffix(base, PartialSuffix) {
			return nil
		}

		kind, unreadable := Classify(path)
		if kind == KindUnknown && unreadable == nil {
			return nil
		}
		if unreadable != nil && isDir(path) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		jobs = append(jobs, Job{
			SrcPath: path,
			// An earlier run may have written an unreadable file's output, so no other file may take that name.
			DstPath:    filepath.Join(dst, dstRel(rel, cmp.Or(kind, kindFromExt(path)))),
			RelPath:    rel,
			Kind:       kind,
			SrcSize:    info.Size(),
			SrcMod:     info.ModTime().Unix(),
			Unreadable: unreadable,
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

// WalkDir does not follow links, so it reports a link to a directory as a file.
func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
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
