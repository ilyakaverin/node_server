package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"syscall"
	"testing"
)

const (
	a = "https://example.org/storage/a.docx"
	b = "https://example.org/storage/b.xml"
	c = "https://example.org/storage/c.docx"
)

func openTestStore(t *testing.T, path string) *Store {
	t.Helper()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return store
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func save(t *testing.T, s *Store, id string, urls ...string) {
	t.Helper()
	if err := s.Save(id, urls); err != nil {
		t.Fatal(err)
	}
}

func compare(t *testing.T, s *Store, id string, want Change, urls ...string) {
	t.Helper()
	if got, err := s.Compare(id, urls); err != nil || got != want {
		t.Fatalf("Compare(%q, %v) = %v, %v, want %v", id, urls, got, err, want)
	}
}

func TestSnapshotComparison(t *testing.T) {
	path := filepath.Join(t.TempDir(), "database.json")
	s := openTestStore(t, path)
	compare(t, s, "bank", Unchanged)
	compare(t, s, "bank", FirstRun, a, b)
	compare(t, s, "bank", FirstRun, a, b)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("comparison created the database: %v", err)
	}

	save(t, s, "bank", a, b)
	compare(t, s, "bank", Unchanged, a, b)
	compare(t, s, "bank", Unchanged, b, a)
	compare(t, s, "bank", Unchanged, a, a)
	compare(t, s, "bank", Unchanged, a)
	compare(t, s, "bank", Unchanged)
	compare(t, s, "other", FirstRun, a)
	compare(t, s, "toString", FirstRun, a)

	// If the caller declines to save, the same update remains pending.
	compare(t, s, "bank", NewFiles, a, b, c)
	compare(t, s, "bank", NewFiles, c)
	compare(t, s, "bank", Unchanged, a, b)
	save(t, s, "bank", c)
	compare(t, s, "bank", Unchanged, c)
	compare(t, s, "bank", NewFiles, a)
	save(t, s, "empty")
	compare(t, s, "empty", NewFiles, a)
}

func TestLegacyRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "database.json")
	legacy := `{"users":[42],"parsedFiles":{"bank":["` + a + `"],"other":["` + c + `"],"empty":[]}}`
	if err := os.WriteFile(path, []byte(legacy), 0640); err != nil {
		t.Fatal(err)
	}
	s := openTestStore(t, path)
	compare(t, s, "bank", Unchanged, a)
	compare(t, s, "empty", NewFiles, b)
	compare(t, s, "bank", NewFiles, b)
	if string(read(t, path)) != legacy {
		t.Fatal("comparison rewrote the legacy file")
	}

	const exact = "https://example.org/отчёт%2F1?a=1&b=x+y"
	save(t, s, "bank", b, exact)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTestStore(t, path)
	compare(t, s, "bank", Unchanged, exact)
	compare(t, s, "bank", NewFiles, a)
	compare(t, s, "other", Unchanged, c)
	// Decode independently from the production loader. Only parsedFiles remains.
	var got map[string]map[string][]string
	if err := json.Unmarshal(read(t, path), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string][]string{
		"parsedFiles": {"bank": {b, exact}, "other": {c}, "empty": {}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("saved %v, want %v", got, want)
	}
}

func TestConcurrentResourceUpdates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "database.json")
	s := openTestStore(t, path)
	save(t, s, "existing", a)
	const count = 32
	var ready, done sync.WaitGroup
	ready.Add(count)
	start := make(chan struct{})
	for i := range count {
		done.Go(func() {
			id := fmt.Sprintf("resource_%d", i)
			urls := []string{a, b + "?id=" + id}
			change, err := s.Compare(id, urls)
			ready.Done()
			<-start // All workers compared the same state before any save.
			if err != nil || change != FirstRun {
				t.Errorf("initial %s: %v, %v", id, change, err)
				return
			}
			if err := s.Save(id, urls); err != nil {
				t.Errorf("save %s: %v", id, err)
				return
			}
			if change, err := s.Compare(id, urls); err != nil || change != Unchanged {
				t.Errorf("reread %s: %v, %v", id, change, err)
			}
		})
	}
	ready.Wait()
	close(start)
	done.Wait()
	compare(t, s, "existing", Unchanged, a)
	for i := range count {
		id := fmt.Sprintf("resource_%d", i)
		compare(t, s, id, Unchanged, a, b+"?id="+id)
	}
}

func TestExclusiveLock(t *testing.T) {
	// The child only attempts to acquire the lock in the parent's temporary
	// directory. It never reads or writes a snapshot.
	if os.Getenv("KAZNA_TEST_LOCK_CHILD") == "1" {
		other, err := Open("database.json")
		if err == nil {
			other.Close()
		}
		if !errors.Is(err, ErrLocked) {
			t.Fatalf("child lock attempt: %v", err)
		}
		return
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "database.json")
	s := openTestStore(t, path)
	if other, err := Open(path); !errors.Is(err, ErrLocked) {
		if other != nil {
			other.Close()
		}
		t.Fatalf("second handle: %v", err)
	}
	save(t, s, "bank", a)
	save(t, s, "bank", b)
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestExclusiveLock$")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "KAZNA_TEST_LOCK_CHILD=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("lock did not survive replacement: %v\n%s", err, output)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	next := openTestStore(t, path)
	if err := s.Save("bank", []string{c}); !errors.Is(err, os.ErrClosed) {
		t.Errorf("closed store save: %v", err)
	}
	if _, err := s.Compare("bank", nil); !errors.Is(err, os.ErrClosed) {
		t.Errorf("closed store read: %v", err)
	}
	compare(t, next, "bank", Unchanged, b)
}

func TestUnsafeLockPaths(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "database.json")
	if err := os.Symlink("other", path+".lock"); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(path); err == nil {
		s.Close()
		t.Fatal("followed lock symlink")
	}
	if _, err := os.Stat(filepath.Join(dir, "other")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lock target touched: %v", err)
	}
	path = filepath.Join(dir, "second.json")
	if err := syscall.Mkfifo(path+".lock", 0600); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(path); err == nil {
		s.Close()
		t.Fatal("accepted FIFO as lock")
	}
}

func TestRelativePathStaysWithLock(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	s := openTestStore(t, "database.json")
	t.Chdir(t.TempDir())
	save(t, s, "bank", a)
	if _, err := os.Stat(filepath.Join(dir, "database.json")); err != nil {
		t.Fatalf("save used a different directory from the lock: %v", err)
	}
}
