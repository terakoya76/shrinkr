package plan

import "os"

// ShouldSkip reports whether the destination already reflects src (idempotent
// re-runs). The destination is DstPath, or OriginalPath when it holds a copy of
// the source that was kept uncompressed. It is considered current if it exists,
// is non-empty, and its mtime is not older than src's mtime. An output that
// several sources share may come from another one, so it does not count.
// With overwrite, no destination is current. A DstPath that is the source
// itself is always skipped, because it must never be overwritten.
func ShouldSkip(job Job, overwrite bool) bool {
	output, err := os.Stat(job.DstPath)
	if err == nil {
		if src, err := os.Stat(job.SrcPath); err == nil && os.SameFile(src, output) {
			return true
		}
	}
	if overwrite {
		return false
	}
	if err == nil && !job.OutputShared && isCurrent(output, job) {
		return true
	}
	original, err := os.Stat(job.OriginalPath())
	if err != nil || !isCurrent(original, job) {
		return false
	}
	isCopy, err := job.HasOriginalCopy()
	return err == nil && isCopy
}

func isCurrent(info os.FileInfo, job Job) bool {
	return info.Size() > 0 && info.ModTime().Unix() >= job.SrcMod
}
