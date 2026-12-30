package instance

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

// The caches hold what the program can make again. Each build has its own folder, with an owner file: only folders that
// have it are ever removed.
const (
	cacheRoot = "cache"
	cacheMark = ".omnitalon-cache"
)

var buildName = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._-]*$`) // the versions accepted by tools/build.sh

// CacheDir creates the cache folder of a build of the program.
func CacheDir(dir, build string) (string, error) {
	if !buildName.MatchString(build) {
		return "", fmt.Errorf("build name %q", build)
	}
	folder := filepath.Join(dir, cacheRoot, build)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", err
	}
	return folder, os.WriteFile(filepath.Join(folder, cacheMark), []byte("Folder created by Omnitalon, which removes it.\n"), 0o600)
}

// PurgeCaches removes the caches of the other builds. The caller has the lock, so none of them is in use.
func PurgeCaches(dir, build string) error {
	root := filepath.Join(dir, cacheRoot)
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	errs := []error{err}
	for _, entry := range entries {
		folder := filepath.Join(root, entry.Name())
		if entry.Name() == build || !entry.IsDir() { // a link is not a folder here
			continue
		}
		if info, err := os.Lstat(filepath.Join(folder, cacheMark)); err != nil || !info.Mode().IsRegular() {
			continue
		}
		errs = append(errs, purge(folder))
	}
	return errors.Join(errs...)
}

// purge removes the owner file last: after an interruption, the next start finishes the work.
func purge(folder string) error {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() != cacheMark {
			if err := os.RemoveAll(filepath.Join(folder, entry.Name())); err != nil {
				return err
			}
		}
	}
	return os.RemoveAll(folder)
}
