package image

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/image/webp"

	"github.com/terakoya76/shrinkr/internal/extcmd"
)

var ErrNoCWebP = errors.New("cwebp not installed; skipping WebP file")

type WebPOptions struct {
	MaxEdge int
	Quality int
}

// EncodeWebP re-encodes a WebP via cwebp, scaled so that the longer edge is at
// most opts.MaxEdge. There is no pure-Go WebP encoder in the standard library,
// so if cwebp is missing we return ErrNoCWebP and the caller reports it as a
// skip.
func EncodeWebP(ctx context.Context, r extcmd.Runner, src, dst string, opts WebPOptions) error {
	if _, err := r.LookPath("cwebp"); err != nil {
		return ErrNoCWebP
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	resize, err := cwebpResizeArgs(src, opts.MaxEdge)
	if err != nil {
		return err
	}
	args := append([]string{
		"-q", fmt.Sprintf("%d", opts.Quality),
		"-m", "6",
		"-quiet",
	}, resize...)
	out, err := r.Run(ctx, "cwebp", append(args, src, "-o", dst)...)
	if err != nil {
		return fmt.Errorf("cwebp: %w: %s", err, string(out))
	}
	return nil
}

// cwebpResizeArgs reads the size first because -resize also enlarges, and only
// recent versions of cwebp can be told not to.
func cwebpResizeArgs(src string, maxEdge int) ([]string, error) {
	if maxEdge <= 0 {
		return nil, nil
	}
	f, err := os.Open(src)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	size, err := webp.DecodeConfig(f)
	if err != nil {
		return nil, fmt.Errorf("read WebP size: %w", err)
	}
	if max(size.Width, size.Height) <= maxEdge {
		return nil, nil
	}
	// cwebp derives a zero side from the aspect ratio
	if size.Width >= size.Height {
		return []string{"-resize", strconv.Itoa(maxEdge), "0"}, nil
	}
	return []string{"-resize", "0", strconv.Itoa(maxEdge)}, nil
}
