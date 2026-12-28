package image

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func writePNG(t *testing.T, img image.Image) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "src.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestEncodeJPEGWithoutCJPEG(t *testing.T) {
	cases := []struct {
		name          string
		width, height int
		maxEdge       int
		want          image.Point
	}{
		{"caps the width of a landscape image", 40, 20, 10, image.Pt(10, 5)},
		{"caps the height of a portrait image", 20, 40, 10, image.Pt(5, 10)},
		{"never enlarges", 40, 20, 41, image.Pt(40, 20)},
		{"has no cap at zero", 40, 20, 0, image.Pt(40, 20)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := writePNG(t, image.NewRGBA(image.Rect(0, 0, c.width, c.height)))
			dst := filepath.Join(t.TempDir(), "new", "out.jpg")
			opts := JPEGOptions{MaxEdge: c.maxEdge, Quality: 80}
			if err := EncodeJPEG(context.Background(), &fakeRunner{}, src, dst, opts); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(dst)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			got, format, err := image.DecodeConfig(f)
			if err != nil {
				t.Fatal(err)
			}
			if size := image.Pt(got.Width, got.Height); format != "jpeg" || size != c.want {
				t.Errorf("got %s %v, want jpeg %v", format, size, c.want)
			}
		})
	}
}

func TestEncodeJPEGWithoutCJPEGUsesQuality(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			img.Set(x, y, color.RGBA{uint8(x * 37), uint8(y * 53), uint8(x * y), 255})
		}
	}
	src := writePNG(t, img)
	size := func(quality int) int {
		dst := filepath.Join(t.TempDir(), "out.jpg")
		if err := EncodeJPEG(context.Background(), &fakeRunner{}, src, dst, JPEGOptions{Quality: quality}); err != nil {
			t.Fatal(err)
		}
		return len(readFile(t, dst))
	}
	if low, high := size(10), size(90); low >= high {
		t.Errorf("quality 10 gave %d bytes, want fewer than the %d bytes of quality 90", low, high)
	}
}

func TestEncodeJPEGWithCJPEG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 1))
	img.Set(0, 0, color.RGBA{1, 2, 3, 255})
	img.Set(1, 0, color.RGBA{4, 5, 6, 255})
	src := writePNG(t, img)
	dst := filepath.Join(t.TempDir(), "out.jpg")
	tmp := useTempDir(t)

	var input string
	r := &fakeRunner{installed: "cjpeg", run: func(args []string) ([]byte, error) {
		input = readFile(t, args[len(args)-1])
		writeFile(t, flagValue(t, args, "-outfile"), "encoded")
		return nil, nil
	}}
	if err := EncodeJPEG(context.Background(), r, src, dst, JPEGOptions{Quality: 72}); err != nil {
		t.Fatal(err)
	}
	if want := "P6\n2 1\n255\n\x01\x02\x03\x04\x05\x06"; input != want {
		t.Errorf("cjpeg read %q, want %q", input, want)
	}
	if got := readFile(t, dst); got != "encoded" {
		t.Errorf("dst holds %q, want the output of cjpeg", got)
	}
	assertFlag(t, r.args, "-quality", "72")
	if !slices.Contains(r.args, "-optimize") {
		t.Errorf("cjpeg ran without -optimize: %v", r.args)
	}
	assertEmptyDir(t, tmp)
}

func TestEncodeJPEGReportsCJPEGFailure(t *testing.T) {
	src := writePNG(t, image.NewRGBA(image.Rect(0, 0, 1, 1)))
	tmp := useTempDir(t)
	err := EncodeJPEG(context.Background(), failingRunner("cjpeg"), src, filepath.Join(t.TempDir(), "out.jpg"), JPEGOptions{})
	assertShowsFailureOutput(t, err)
	assertEmptyDir(t, tmp)
}
