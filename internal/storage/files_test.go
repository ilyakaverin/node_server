package storage

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func list(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func checkPrivate(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		t.Errorf("%s has mode %v, want regular file with mode 0600", path, info.Mode())
	}
}

func TestAtomicReplacement(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "database.json")
	s := openTestStore(t, path)
	save(t, s, "bank", a)
	old, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	before := read(t, path)
	save(t, s, "bank", b)
	// A reader that opened the previous inode still sees all original bytes.
	oldBytes, err := io.ReadAll(old)
	if err != nil || !bytes.Equal(oldBytes, before) {
		t.Fatalf("open reader observed an in-place update: %v", err)
	}
	compare(t, s, "bank", Unchanged, b)
	compare(t, s, "bank", NewFiles, a)
	checkPrivate(t, path)
	checkPrivate(t, path+".lock")
	if got := list(t, dir); !slices.Equal(got, []string{"database.json", "database.json.lock"}) {
		t.Fatalf("unexpected files: %v", got)
	}
}

func TestCorruptDatabase(t *testing.T) {
	for name, raw := range map[string]string{
		"invalid JSON": "{not json", "empty": "", "null": "null", "array": "[]",
		"trailing input": `{"parsedFiles":{}}{}`, "missing field": "{}",
		"wrong case": `{"ParsedFiles":{}}`, "null map": `{"parsedFiles":null}`,
		"array as map": `{"parsedFiles":[]}`, "invalid UTF-8": "{\"parsedFiles\":{\"bad\":[\"\xff\"]}}",
		"invalid array": `{"parsedFiles":{"bank":"url"}}`,
		"null array":    `{"parsedFiles":{"bank":null}}`,
		"null item":     `{"parsedFiles":{"bank":[null]}}`,
		"number":        `{"parsedFiles":{"bank":[42]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "database.json")
			if err := os.WriteFile(path, []byte(raw), 0640); err != nil {
				t.Fatal(err)
			}
			s := openTestStore(t, path)
			compare(t, s, "bank", FirstRun, a)
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("corrupt database still active: %v", err)
			}
			save(t, s, "bank", a)
			compare(t, s, "bank", Unchanged, a)
			names := list(t, dir)
			if len(names) != 3 || !strings.HasPrefix(names[1], "database.json.corrupt-") {
				t.Fatalf("expected exactly one backup: %v", names)
			}
			backup := filepath.Join(dir, names[1])
			checkPrivate(t, backup)
			if !bytes.Equal(read(t, backup), []byte(raw)) {
				t.Error("backup differs from original")
			}
		})
	}
}

func TestSuccessiveCorruptionsKeepBothBackups(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "database.json")
	s := openTestStore(t, path)
	for _, raw := range []string{"broken A", "broken B"} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		save(t, s, "bank", b)
	}
	var backups []string
	for _, name := range list(t, dir) {
		if strings.HasPrefix(name, "database.json.corrupt-") {
			backups = append(backups, string(read(t, filepath.Join(dir, name))))
		}
	}
	slices.Sort(backups)
	if !slices.Equal(backups, []string{"broken A", "broken B"}) {
		t.Fatalf("lost a backup: %v", backups)
	}
}

func TestReadErrorsPreserveState(t *testing.T) {
	for _, kind := range []string{"directory", "symlink", "fifo", "oversized"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "database.json")
			s := openTestStore(t, path)
			var err error
			switch kind {
			case "directory":
				err = os.Mkdir(path, 0700)
			case "symlink":
				err = os.Symlink("missing", path)
			case "fifo":
				err = syscall.Mkfifo(path, 0600)
			case "oversized":
				save(t, s, "bank", a)
				err = os.Truncate(path, maxDatabaseBytes+1)
			}
			if err != nil {
				t.Fatal(err)
			}
			before, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.Compare("bank", []string{a}); err == nil {
				t.Error("read error treated as empty state")
			}
			if err := s.Save("bank", []string{b}); err == nil {
				t.Error("save ignored read error")
			}
			after, err := os.Lstat(path)
			if err != nil || !os.SameFile(before, after) || before.Size() != after.Size() || len(list(t, dir)) != 2 {
				t.Fatalf("state changed after read error: %v", err)
			}
		})
	}
}

func TestPermissionFailures(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission tests require an unprivileged user")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "database.json")
	s := openTestStore(t, path)
	save(t, s, "bank", a)
	before := read(t, path)
	if err := os.Chmod(path, 0000); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Compare("bank", []string{b}); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("unreadable database: %v", err)
	}
	if err := s.Save("bank", []string{b}); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("save over unreadable database: %v", err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	if err := s.Save("bank", []string{b}); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("temp file creation: %v", err)
	}
	if !bytes.Equal(read(t, path), before) {
		t.Fatal("prior snapshot lost on write failure")
	}

	// Existing file is writable but creation of any backup is denied.
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Compare("bank", []string{c}); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("failed backup treated as successful: %v", err)
	}
	if err := s.Save("bank", []string{c}); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("failed backup allowed a save: %v", err)
	}
	if string(read(t, path)) != "broken" || len(list(t, dir)) != 2 {
		t.Fatal("corrupt original lost or temporary files left behind")
	}
}

func TestFailedReplacementCleansTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "database.json")
	if err := os.Mkdir(dst, 0700); err != nil {
		t.Fatal(err)
	}
	if err := replace(dst, []byte("{}")); err == nil {
		t.Fatal("rename onto a directory succeeded")
	}
	if names := list(t, dir); !slices.Equal(names, []string{"database.json"}) {
		t.Fatalf("unexpected files after failed rename: %v", names)
	}
}

func TestRejectedWriteLeavesSnapshotIntact(t *testing.T) {
	path := filepath.Join(t.TempDir(), "database.json")
	s := openTestStore(t, path)
	save(t, s, "bank", a)
	before := read(t, path)
	for _, invalid := range []string{"", "\xff"} {
		if err := s.Save("bank", []string{invalid}); err == nil {
			t.Error("invalid link accepted")
		}
	}
	if err := replace(path, make([]byte, maxDatabaseBytes+1)); !errors.Is(err, errTooLarge) {
		t.Fatalf("oversized output: %v", err)
	}
	if !bytes.Equal(read(t, path), before) {
		t.Fatal("rejected save changed the original")
	}
}
