package image

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/terakoya76/shrinkr/internal/extcmd"
)

// CopyMetadata copies EXIF/XMP tags from src to dst using exiftool when
// available. If exiftool is not installed the call is a no-op and returns nil.
// dst's mtime is also aligned to src's mtime regardless.
func CopyMetadata(ctx context.Context, r extcmd.Runner, src, dst string) error {
	if _, err := r.LookPath("exiftool"); err == nil {
		out, err := r.Run(ctx, "exiftool",
			"-TagsFromFile", src,
			"-overwrite_original",
			"-preserve",
			"-q", "-q",
			dst,
		)
		if err != nil {
			// exiftool refuses to run while the temporary file of a killed run exists.
			_ = os.Remove(dst + "_exiftool_tmp")
			return fmt.Errorf("exiftool: %w: %s", err, string(out))
		}
	}
	return alignMtime(src, dst)
}

func alignMtime(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	return os.Chtimes(dst, time.Now(), info.ModTime())
}
