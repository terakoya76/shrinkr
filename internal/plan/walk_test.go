package plan

import (
	"os"
	"path/filepath"
	"sort"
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
	src := writeSources(t, "a.HEIC", "a.jpg")
	unreadable := filepath.Join(src, "a.jpg")
	if err := os.Chmod(unreadable, 0); err != nil {
		t.Fatal(err)
	}
	if f, err := os.Open(unreadable); err == nil {
		f.Close()
		t.Skip("this user can read every file")
	}
	jobs, err := Walk(WalkOptions{Src: src, Dst: src})
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || jobs[0].RelPath != "a.HEIC" || jobs[0].OutputTakenBy != "a.jpg" {
		t.Errorf("got %+v, want only a.HEIC with its output taken by a.jpg", jobs)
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
