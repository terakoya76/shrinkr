//go:build unix

package cmd

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/terakoya76/shrinkr/internal/config"
	"github.com/terakoya76/shrinkr/internal/report"
)

func TestProcessJobGivesOriginalItsNameOnlyWhenComplete(t *testing.T) {
	job := heicJob(t)
	if err := os.Remove(job.SrcPath); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(job.SrcPath, 0o600); err != nil {
		t.Fatal(err)
	}
	r := &heifRunner{convert: func(dst string) error { return writeJPEG(dst, 40, 20) }}
	done := make(chan report.Result, 1)
	go func() {
		done <- processJob(context.Background(), r, job, config.Preset{JPEGQuality: 80, MinSavings: 0.1}, false)
	}()

	// O_RDWR opens a FIFO without a wait for the reader.
	src, err := os.OpenFile(job.SrcPath, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	// More than a pipe holds, so the write returns only after the copy has started.
	content := make([]byte, 4<<20)
	// Without a deadline, a job that fails before the copy would block the write forever.
	if err := src.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := src.Write(content); err != nil {
		src.Close()
		res := <-done
		t.Fatalf("write: %v; action = %v, err = %v", err, res.Action, res.Err)
	}
	kept := filepath.Join(filepath.Dir(job.DstPath), "a.heic")
	assertMissing(t, kept)

	if err := src.Close(); err != nil {
		t.Fatal(err)
	}
	if res := <-done; res.Action != report.ActionCopied {
		t.Fatalf("action = %v, err = %v, want copied", res.Action, res.Err)
	}
	info, err := os.Stat(kept)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != int64(len(content)) {
		t.Errorf("size = %d, want %d", info.Size(), len(content))
	}
}
