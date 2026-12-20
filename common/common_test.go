package common

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestAtomicWriteFile_PreservesOriginalAndCleansTempOnError(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "known_hosts")
	original := "example.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAA\n"

	if err := os.WriteFile(target, []byte(original), 0600); err != nil {
		t.Fatalf("failed to seed target file: %v", err)
	}

	writeErr := errors.New("simulated ENOSPC")
	err := AtomicWriteFile(target, func(w io.Writer) error {
		if _, err := w.Write([]byte("partial data")); err != nil {
			return err
		}
		return writeErr
	})
	if !errors.Is(err, writeErr) {
		t.Fatalf("expected error wrapping %v, got %v", writeErr, err)
	}

	// Original file must remain intact.
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("failed to read target: %v", err)
	}
	if string(got) != original {
		t.Errorf("original content modified: got %q, want %q", string(got), original)
	}

	// No temp files should remain in dir.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("failed to read dir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "known_hosts" {
		names := make([]string, len(entries))
		for i, e := range entries {
			names[i] = e.Name()
		}
		t.Errorf("expected only known_hosts in dir, found: %v", names)
	}
}

func TestAtomicWriteFileWithMode(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "sample.txt")

	// New file with mode=0 defaults to 0644 (subject to umask).
	if err := AtomicWriteFileWithMode(target, 0, func(w io.Writer) error {
		_, err := w.Write([]byte("v1"))
		return err
	}); err != nil {
		t.Fatalf("AtomicWriteFileWithMode failed: %v", err)
	}

	// Change mode explicitly to 0600, then overwrite with mode=0 and verify 0600 is preserved.
	if err := os.Chmod(target, 0600); err != nil {
		t.Fatalf("chmod failed: %v", err)
	}
	if err := AtomicWriteFileWithMode(target, 0, func(w io.Writer) error {
		_, err := w.Write([]byte("v2"))
		return err
	}); err != nil {
		t.Fatalf("AtomicWriteFileWithMode preserve failed: %v", err)
	}

	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("stat failed: %v", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Errorf("expected preserved mode 0600, got %o", info.Mode().Perm())
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}
	if string(got) != "v2" {
		t.Errorf("expected content v2, got %q", string(got))
	}
}
