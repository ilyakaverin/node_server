package storage

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const maxDatabaseBytes = 32 << 20

var errTooLarge = errors.New("database exceeds 32 MiB")

// O_NONBLOCK prevents waiting on a FIFO before we can check the file type.
func openRegular(path string, flags int) (*os.File, int64, error) {
	f, err := os.OpenFile(path, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, 0, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, 0, fmt.Errorf("expected a regular file at %s", path)
	}
	return f, info.Size(), nil
}

func readDatabase(path string) ([]byte, error) {
	f, size, err := openRegular(path, os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if size > maxDatabaseBytes {
		return nil, errTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(f, maxDatabaseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxDatabaseBytes {
		return nil, errTooLarge
	}
	return data, nil
}

// writeUnique returns a closed, synced file in the target directory. CreateTemp
// creates it exclusively with private permissions, including for backups.
func writeUnique(dir, pattern string, data []byte) (string, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", errors.Join(err, os.Remove(f.Name()))
	}
	return f.Name(), nil
}

func replace(path string, data []byte) error {
	if len(data) > maxDatabaseBytes {
		return errTooLarge
	}
	dir := filepath.Dir(path)
	tmp, err := writeUnique(dir, filepath.Base(path)+".tmp-*", data)
	if err != nil {
		return fmt.Errorf("write database temp file: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("database replaced but directory sync failed: %w", err)
	}
	return nil
}

func backupCorrupt(path string, data []byte) (string, error) {
	dir := filepath.Dir(path)
	stamp := time.Now().UTC().Format("2006-01-02T15-04-05Z")
	name, err := writeUnique(dir, filepath.Base(path)+".corrupt-"+stamp+"-*", data)
	if err != nil {
		return "", err
	}
	// The original is the only reliable copy until the new name is durable.
	if err := syncDir(dir); err != nil {
		return "", err
	}
	if err := os.Remove(path); err != nil {
		return "", err
	}
	if err := syncDir(dir); err != nil {
		return "", fmt.Errorf("corrupt database saved as %s but directory sync failed: %w", name, err)
	}
	return name, nil
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
