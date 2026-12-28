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

func TestEncodeWebPResize(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		maxEdge int
		want    []string
	}{
		{"caps the width of a landscape image", "landscape.webp", 100, []string{"100", "0"}},
		{"caps the height of a portrait image", "portrait.webp", 100, []string{"0", "100"}},
		{"never enlarges", "landscape.webp", 401, nil},
		{"keeps an image that already fits", "landscape.webp", 400, nil},
		{"has no cap at zero", "landscape.webp", 0, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := &fakeRunner{installed: "cwebp"}
			dst := filepath.Join(t.TempDir(), "out.webp")
			opts := WebPOptions{MaxEdge: c.maxEdge, Quality: 80}
			if err := EncodeWebP(context.Background(), r, filepath.Join("testdata", c.src), dst, opts); err != nil {
				t.Fatal(err)
			}
			var got []string
			if i := slices.Index(r.args, "-resize"); i >= 0 {
				got = r.args[i+1 : i+3]
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("-resize %v, want %v", got, c.want)
			}
		})
	}
}

func TestEncodeWebPRejectsUnreadableSize(t *testing.T) {
	src := filepath.Join(t.TempDir(), "src.webp")
	writeFile(t, src, "not a webp")
	r := &fakeRunner{installed: "cwebp"}
	err := EncodeWebP(context.Background(), r, src, filepath.Join(t.TempDir(), "out.webp"), WebPOptions{MaxEdge: 100})
	if err == nil {
		t.Error("accepted a file whose size cannot be read")
	}
	if r.args != nil {
		t.Error("ran cwebp without knowing the size")
	}
}
