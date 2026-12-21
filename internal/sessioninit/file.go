// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// writeFile replaces path's content atomically, with mode perm, the
// content on disk before the rename.
func writeFile(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("sessioninit: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sessioninit: %w", err)
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sessioninit: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sessioninit: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("sessioninit: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("sessioninit: %w", err)
	}
	return nil
}

// lockStale is the age at which a lock directory counts as abandoned.
// Claude Code's lock library uses the same threshold and touches the
// directory of a lock it holds every 5 seconds.
const lockStale = 10 * time.Second

// lockWait bounds the wait for a lock another process holds.
var lockWait = 30 * time.Second

// lock takes the lock Claude Code takes to save path: the directory
// path.lock, which mkdir creates only when it is absent. It waits while
// another process holds the lock and takes over one older than
// lockStale. The returned function releases it.
func lock(path string) (func(), error) {
	dir := path + ".lock"
	deadline := time.Now().Add(lockWait)
	for {
		err := os.Mkdir(dir, 0o700)
		if err == nil {
			return func() { _ = os.Remove(dir) }, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("sessioninit: %w", err)
		}
		fi, err := os.Stat(dir)
		if err == nil && time.Since(fi.ModTime()) > lockStale {
			_ = os.Remove(dir)
			continue
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("sessioninit: %w", err)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("sessioninit: %s held for over %v", dir, lockWait)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// updateLocked is updateFile under lock(path).
func updateLocked(path string, edit func([]byte) ([]byte, error)) error {
	unlock, err := lock(path)
	if err != nil {
		return err
	}
	defer unlock()
	return updateFile(path, edit)
}
