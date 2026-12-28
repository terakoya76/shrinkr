package image

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/terakoya76/shrinkr/internal/runner"
)

var ErrNoHEIFConvert = errors.New("heif-convert not installed; skipping HEIC file")

// DecodeHEIC converts src to a temporary near-lossless JPEG via heif-convert
// and returns its path. The caller compresses it and removes it. It creates
// dstDir, where the caller writes the result, before the conversion so that an
// unusable destination fails first. It returns ErrNoHEIFConvert when
// heif-convert is not installed.
func DecodeHEIC(ctx context.Context, r runner.Runner, src, dstDir string) (string, error) {
	if _, err := r.LookPath("heif-convert"); err != nil {
		return "", ErrNoHEIFConvert
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp("", "shrinkr-*.jpg")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	tmp.Close()

	out, err := r.Run(ctx, "heif-convert", "-q", "95", src, tmpPath)
	if err != nil {
		os.Remove(tmpPath)
		return "", fmt.Errorf("heif-convert: %w: %s", err, string(out))
	}
	return tmpPath, nil
}
