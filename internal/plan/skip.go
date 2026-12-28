package plan

import "os"

// ShouldSkip reports whether dst already reflects src (idempotent re-runs).
// A destination is considered current if it exists, is non-empty, and its
// mtime is not older than src's mtime. An output that several sources share may
// come from another one, so it does not count.
// With overwrite, no destination is current. A destination that is the source
// itself is always skipped, because it must never be overwritten.
func ShouldSkip(job Job, overwrite bool) bool {
	info, err := os.Stat(job.DstPath)
	if err != nil {
		return false
	}
	if src, err := os.Stat(job.SrcPath); err == nil && os.SameFile(src, info) {
		return true
	}
	if overwrite || job.OutputShared || info.Size() == 0 {
		return false
	}
	return info.ModTime().Unix() >= job.SrcMod
}
