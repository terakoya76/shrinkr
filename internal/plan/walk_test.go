package plan

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

func writeSources(t *testing.T, names ...string) string {
	t.Helper()
	src := t.TempDir()
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(src, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return src
}

func makeUnreadable(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if f, err := os.Open(path); err == nil {
		f.Close()
		t.Skip("this user can read every file")
	}
}

func TestJobOriginalPath(t *testing.T) {
	for _, tc := range []struct {
		src, dst string
		kind     Kind
		want     string
	}{
		{"in/a.HEIC", "out/a.jpg", KindHEIC, "out/a.HEIC"},
		{"in/a.mov", "out/a.mp4", KindVideo, "out/a.mov"},
		{"in/a.mp4", "out/a.mp4", KindVideo, "out/a.mp4"},
		// The file holds JPEG data, so the output name fits it better than its own name.
		{"in/a.HEIC", "out/a.jpg", KindJPEG, "out/a.jpg"},
	} {
		job := Job{SrcPath: filepath.FromSlash(tc.src), DstPath: filepath.FromSlash(tc.dst), Kind: tc.kind}
		if got := job.OriginalPath(); got != filepath.FromSlash(tc.want) {
			t.Errorf("%s (%s): got %q, want %q", tc.src, tc.kind, got, tc.want)
		}
	}
}

func TestJobOriginalPathIsNoOutputOfAnotherFile(t *testing.T) {
	src := writeSources(t, "a.heic", "b.HEIC", "c.mov")
	for _, name := range []string{"a.jpg", "b.JPG", "c.heic"} {
		if err := os.WriteFile(filepath.Join(src, name), []byte("\x00\x00\x00\x18ftypisom"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := Walk(WalkOptions{Src: src, Dst: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range jobs {
		for _, other := range jobs {
			if job.RelPath != other.RelPath && strings.EqualFold(job.OriginalPath(), other.DstPath) {
				t.Errorf("%s is kept at %s, the output of %s", job.RelPath, job.OriginalPath(), other.RelPath)
			}
		}
	}
}

func TestJobOriginalIsSourceWithUnreadableSource(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.heic")
	for _, dst := range []string{dir, t.TempDir()} {
		job := Job{SrcPath: src, DstPath: filepath.Join(dst, "a.jpg"), Kind: KindHEIC}
		if _, err := job.OriginalIsSource(); err == nil {
			t.Errorf("destination %s: want an error, because the answer is unknown", dst)
		}
	}
}

func TestJobHasOriginalCopyComparesWholeFile(t *testing.T) {
	job := Job{
		SrcPath: filepath.Join(t.TempDir(), "a.mov"),
		DstPath: filepath.Join(t.TempDir(), "a.mp4"),
		Kind:    KindVideo,
	}
	content := make([]byte, 200*1024)
	if err := os.WriteFile(job.SrcPath, content, 0o600); err != nil {
		t.Fatal(err)
	}
	for last, want := range map[byte]bool{0: true, 1: false} {
		content[len(content)-1] = last
		if err := os.WriteFile(job.OriginalPath(), content, 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := job.HasOriginalCopy(); got != want || err != nil {
			t.Errorf("last byte %d: got %v, %v, want %v", last, got, err, want)
		}
	}
}

func TestWalkMirrorsTreeAndRewritesHEICandVideo(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()

	mustWrite := func(rel, ext string) {
		p := filepath.Join(src, rel+ext)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("a/photo1", ".jpg")
	mustWrite("a/photo2", ".heic")
	mustWrite("b/clip1", ".mov")
	mustWrite("b/clip2", ".mp4")
	mustWrite("b/metadata", ".json") // must be skipped
	if err := os.WriteFile(filepath.Join(src, "a", "photo1.jpg"+PartialSuffix), []byte("\xff\xd8\xff"), 0o644); err != nil {
		t.Fatal(err)
	}

	jobs, err := Walk(WalkOptions{Src: src, Dst: dst})
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(jobs))
	for i, j := range jobs {
		rel, _ := filepath.Rel(dst, j.DstPath)
		got[i] = rel
	}
	sort.Strings(got)
	want := []string{
		filepath.Join("a", "photo1.jpg"),
		filepath.Join("a", "photo2.jpg"),
		filepath.Join("b", "clip1.mp4"),
		filepath.Join("b", "clip2.mp4"),
	}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("dst[%d]=%q want %q", i, got[i], want[i])
		}
	}
}

func TestWalkGivesSharedOutputToOneInput(t *testing.T) {
	src := writeSources(t, "a.HEIC", "a.jpg", "b.heic", "b.heif", "c.mov", "c.mp4", "d.heic")
	jobs, err := Walk(WalkOptions{Src: src, Dst: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"a.HEIC": "a.jpg", "b.heif": "b.heic", "c.mov": "c.mp4"}
	for _, job := range jobs {
		if job.OutputTakenBy != want[job.RelPath] {
			t.Errorf("%s: output taken by %q, want %q", job.RelPath, job.OutputTakenBy, want[job.RelPath])
		}
	}
}

func TestWalkFindsSharedOutputOfFilteredFile(t *testing.T) {
	src := writeSources(t, "a.HEIC", "a.jpg")
	for _, tc := range []struct {
		include, exclude string
		want             Job
	}{
		{include: "*.HEIC", want: Job{RelPath: "a.HEIC", OutputTakenBy: "a.jpg"}},
		{exclude: "*.jpg", want: Job{RelPath: "a.HEIC", OutputTakenBy: "a.jpg"}},
		{include: "*.jpg", want: Job{RelPath: "a.jpg", OutputShared: true}},
	} {
		jobs, err := Walk(WalkOptions{Src: src, Dst: t.TempDir(), IncludeGlob: tc.include, ExcludeGlob: tc.exclude})
		if err != nil {
			t.Fatal(err)
		}
		if len(jobs) != 1 {
			t.Fatalf("include=%q exclude=%q: got %d jobs, want 1", tc.include, tc.exclude, len(jobs))
		}
		got := Job{RelPath: jobs[0].RelPath, OutputTakenBy: jobs[0].OutputTakenBy, OutputShared: jobs[0].OutputShared}
		if got != tc.want {
			t.Errorf("include=%q exclude=%q: got %+v, want %+v", tc.include, tc.exclude, got, tc.want)
		}
	}
}

func TestWalkFindsSharedOutputOfUnreadableFile(t *testing.T) {
	for _, tc := range []struct {
		unreadable, readable, output string
	}{
		{unreadable: "a.jpg", readable: "a.HEIC", output: "a.jpg"},
		{unreadable: "a.avi", readable: "a.mov", output: "a.mp4"},
	} {
		src := writeSources(t, tc.unreadable, tc.readable)
		makeUnreadable(t, filepath.Join(src, tc.unreadable))
		dst := t.TempDir()
		jobs, err := Walk(WalkOptions{Src: src, Dst: dst})
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]string{tc.readable: tc.unreadable, tc.unreadable: ""}
		if len(jobs) != len(want) {
			t.Fatalf("got %+v, want one job for each of %v", jobs, want)
		}
		for _, job := range jobs {
			if job.OutputTakenBy != want[job.RelPath] {
				t.Errorf("%s: output taken by %q, want %q", job.RelPath, job.OutputTakenBy, want[job.RelPath])
			}
			if output := filepath.Join(dst, tc.output); job.DstPath != output {
				t.Errorf("%s: output %q, want %q", job.RelPath, job.DstPath, output)
			}
		}
	}
}

func TestWalkKeepsUnreadableFiles(t *testing.T) {
	src := writeSources(t, "a.jpg", "no-extension", "left-out.jpg", "a.jpg.json", "readable.txt")
	for _, name := range []string{"a.jpg", "no-extension", "left-out.jpg", "a.jpg.json"} {
		makeUnreadable(t, filepath.Join(src, name))
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(src, "linked-directory")); err != nil {
		t.Fatal(err)
	}
	jobs, err := Walk(WalkOptions{Src: src, Dst: t.TempDir(), ExcludeGlob: "left-out*"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, job := range jobs {
		got = append(got, job.RelPath)
		if !errors.Is(job.Unreadable, fs.ErrPermission) {
			t.Errorf("%s: unreadable = %v, want a permission error", job.RelPath, job.Unreadable)
		}
	}
	if want := []string{"a.jpg", "no-extension"}; !slices.Equal(got, want) {
		t.Errorf("got jobs for %v, want %v", got, want)
	}
}

func TestAssignOutputsIgnoresCaseOnlyWhenTheFileSystemDoes(t *testing.T) {
	for ignoreCase, want := range map[bool]string{true: "a.JPG", false: ""} {
		jobs := []Job{
			{RelPath: "a.HEIC", SrcPath: "in/a.HEIC", DstPath: "out/a.jpg"},
			{RelPath: "a.JPG", SrcPath: "in/a.JPG", DstPath: "out/a.JPG"},
		}
		assignOutputs(jobs, ignoreCase)
		if jobs[0].OutputTakenBy != want || jobs[1].OutputTakenBy != "" {
			t.Errorf("ignoreCase=%v: got %q and %q, want %q and none", ignoreCase, jobs[0].OutputTakenBy, jobs[1].OutputTakenBy, want)
		}
	}
}
