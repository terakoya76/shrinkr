package image

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
)

func TestEncodeWebP(t *testing.T) {
	src := "src.webp"
	dst := filepath.Join(t.TempDir(), "new", "out.webp")
	r := &fakeRunner{installed: "cwebp", run: func(args []string) ([]byte, error) {
		writeFile(t, flagValue(t, args, "-o"), "encoded")
		return nil, nil
	}}
	if err := EncodeWebP(context.Background(), r, src, dst, WebPOptions{Quality: 72}); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, dst); got != "encoded" {
		t.Errorf("dst holds %q, want the output of cwebp", got)
	}
	assertFlag(t, r.args, "-q", "72")
	assertFlag(t, r.args, "-m", "6")
	if !slices.Contains(r.args, src) {
		t.Errorf("cwebp did not read %s: %v", src, r.args)
	}
}

func TestEncodeWebPWithoutCWebP(t *testing.T) {
	err := EncodeWebP(context.Background(), &fakeRunner{}, "src.webp", filepath.Join(t.TempDir(), "out.webp"), WebPOptions{})
	if !errors.Is(err, ErrNoCWebP) {
		t.Errorf("got %v, want ErrNoCWebP", err)
	}
}

func TestEncodeWebPReportsFailure(t *testing.T) {
	err := EncodeWebP(context.Background(), failingRunner("cwebp"), "src.webp", filepath.Join(t.TempDir(), "out.webp"), WebPOptions{})
	assertShowsFailureOutput(t, err)
}
