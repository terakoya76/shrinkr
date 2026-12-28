package plan

import "os"

// ShouldSkip reports whether dst already reflects src (idempotent re-runs).
// A destination is considered current if it exists, is non-empty, and its
// mtime is not older than src's mtime. An output that several sources share may
// come from another one, so it does not count, unless it is the source itself,
// which must never be overwritten.
func ShouldSkip(job Job, overwrite bool) bool {
	if overwrite {
		return false
	}
	info, err := os.Stat(job.DstPath)
	if err != nil {
		return false
	}
	if job.OutputShared {
		src, err := os.Stat(job.SrcPath)
		return err == nil && os.SameFile(src, info)
	}
	if info.Size() == 0 {
		return false
	}
	return info.ModTime().Unix() >= job.SrcMod
}
