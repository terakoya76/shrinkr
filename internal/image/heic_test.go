package image

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDecodeHEIC(t *testing.T) {
	tmp := useTempDir(t)
	src := filepath.Join(t.TempDir(), "src.heic")
	writeFile(t, src, "photo")
	dstDir := filepath.Join(t.TempDir(), "new")
	r := &fakeRunner{installed: "heif-convert", run: func(args []string) ([]byte, error) {
		in, out := args[len(args)-2], args[len(args)-1]
		writeFile(t, out, "decoded "+readFile(t, in))
		return nil, nil
	}}
	path, err := DecodeHEIC(context.Background(), r, src, dstDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != "decoded photo" {
		t.Errorf("%s holds %q, want the decoded photo", path, got)
	}
	if filepath.Dir(path) != tmp || filepath.Ext(path) != ".jpg" {
		t.Errorf("decoded to %s, want a .jpg file in %s", path, tmp)
	}
	assertFlag(t, r.args, "-q", "95")
	if _, err := os.Stat(dstDir); err != nil {
		t.Errorf("the destination was not created: %v", err)
	}
}

func TestDecodeHEICWithoutHEIFConvert(t *testing.T) {
	_, err := DecodeHEIC(context.Background(), &fakeRunner{}, "src.heic", t.TempDir())
	if !errors.Is(err, ErrNoHEIFConvert) {
		t.Errorf("got %v, want ErrNoHEIFConvert", err)
	}
}

func TestDecodeHEICReportsFailure(t *testing.T) {
	tmp := useTempDir(t)
	_, err := DecodeHEIC(context.Background(), failingRunner("heif-convert"), "src.heic", t.TempDir())
	assertShowsFailureOutput(t, err)
	assertEmptyDir(t, tmp)
}

func TestDecodeHEICChecksDestinationFirst(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	writeFile(t, file, "")
	r := &fakeRunner{installed: "heif-convert"}
	if _, err := DecodeHEIC(context.Background(), r, "src.heic", filepath.Join(file, "dir")); err == nil {
		t.Error("accepted a destination inside a file")
	}
	if r.args != nil {
		t.Error("converted the photo before the destination was ready")
	}
}
