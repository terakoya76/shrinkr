package plan

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestShouldSkip(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "out.jpg")

	job := Job{DstPath: dst, SrcMod: time.Now().Unix()}

	if ShouldSkip(job, false) {
		t.Errorf("skip when dst does not exist should be false")
	}

	if err := os.WriteFile(dst, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(1 * time.Hour)
	if err := os.Chtimes(dst, future, future); err != nil {
		t.Fatal(err)
	}
	if !ShouldSkip(job, false) {
		t.Errorf("skip when dst is newer should be true")
	}

	if ShouldSkip(job, true) {
		t.Errorf("overwrite=true should bypass skip")
	}
}

func TestShouldSkipWithSharedOutput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.jpg")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ShouldSkip(Job{SrcPath: "in/a.jpg", DstPath: path, OutputShared: true}, false) {
		t.Error("skipped although the output may come from another file")
	}
	link := filepath.Join(t.TempDir(), "same")
	if err := os.Symlink(filepath.Dir(path), link); err != nil {
		t.Fatal(err)
	}
	// The mtime of a source that is a symlink is that of the link, which can be newer than the file.
	newer := time.Now().Add(time.Hour).Unix()
	for _, shared := range []bool{false, true} {
		for _, overwrite := range []bool{false, true} {
			job := Job{SrcPath: filepath.Join(link, "a.jpg"), DstPath: path, SrcMod: newer, OutputShared: shared}
			if !ShouldSkip(job, overwrite) {
				t.Errorf("shared=%v overwrite=%v: not skipped although the job would overwrite its own source", shared, overwrite)
			}
		}
	}
}

func TestShouldSkipKeptOriginalWithSharedOutput(t *testing.T) {
	src := filepath.Join(t.TempDir(), "b.heic")
	dst := t.TempDir()
	for _, path := range []string{src, filepath.Join(dst, "b.heic")} {
		if err := os.WriteFile(path, []byte("heic"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	job := Job{
		SrcPath:      src,
		DstPath:      filepath.Join(dst, "b.jpg"),
		Kind:         KindHEIC,
		SrcMod:       info.ModTime().Unix(),
		OutputShared: true,
	}
	if !ShouldSkip(job, false) {
		t.Error("not skipped although the destination has a copy of the source under its original name")
	}
	job.SrcMod += 3600
	if ShouldSkip(job, false) {
		t.Error("skipped although the source is newer than its copy")
	}
}
