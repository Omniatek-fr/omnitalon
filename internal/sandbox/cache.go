package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"time"
)

// The user may choose a folder that holds other things: only files with these names, in the folder that wazero uses for
// this build, are ever removed. wazero names a compiled module after a hash and writes it under a temporary name first.
var (
	compiledName  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	temporaryName = regexp.MustCompile(`^[0-9a-f]{64}\..*\.tmp$`)
)

const (
	// The checksum of wazero leaves out a part of the file: a digest of the whole file is kept beside it.
	digestSuffix = ".sha256"

	// A temporary file older than this was left by a child killed while it wrote: a start is not allowed to last that long.
	staleAfter = 10 * time.Minute
)

// verifyCache removes the compiled modules that differ from their digest or have none: wazero then builds them again.
// It also frees the space of the interrupted writes.
func verifyCache(dir string) error {
	folder := cacheFolder(dir)
	entries, err := readFolder(folder)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		path := filepath.Join(folder, entry.Name())
		switch {
		case temporaryName.MatchString(entry.Name()):
			if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > staleAfter {
				os.Remove(path) // only housekeeping: an error does not matter
			}
		case compiledName.MatchString(entry.Name()):
			want, wantErr := os.ReadFile(path + digestSuffix)
			got, gotErr := digest(path)
			if wantErr == nil && gotErr == nil && string(want) == got {
				continue
			}
			if err := removeCompiled(path); err != nil {
				return err
			}
		}
	}
	return nil
}

// signCache writes the missing digests. To be called once a new module has proved to work: verifyCache removed the
// others, so a file without a digest is new. Several programs may share the folder: they write the same content, and a
// rename never shows half of it.
func signCache(dir string) error {
	folder := cacheFolder(dir)
	entries, err := readFolder(folder)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		path := filepath.Join(folder, entry.Name())
		if !compiledName.MatchString(entry.Name()) {
			continue
		}
		if _, err := os.Stat(path + digestSuffix); err == nil {
			continue
		}
		sum, err := digest(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue // another program is building it again
		} else if err != nil {
			return err
		}
		if err := writeByRename(path+digestSuffix, sum); err != nil {
			return err
		}
	}
	return nil
}

// clearCache removes the compiled modules and their digests. The temporary files may belong to another program that is
// starting: verifyCache removes them when they are old.
func clearCache(dir string) error {
	folder := cacheFolder(dir)
	entries, err := readFolder(folder)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if name := strings.TrimSuffix(entry.Name(), digestSuffix); compiledName.MatchString(name) {
			if err := removeCompiled(filepath.Join(folder, name)); err != nil {
				return err
			}
		}
	}
	if info, err := os.Lstat(folder); err == nil && info.IsDir() { // never a link: wazero did not make it
		os.Remove(folder) // refused by the system unless the folder is empty
	}
	return nil
}

// cacheFolder is the folder of dir where wazero keeps what this build compiles. wazero does not export this name: the
// tests of the damaged cache fail if a new version changes it.
func cacheFolder(dir string) string {
	version := "dev"
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range info.Deps {
			if dep.Path == "github.com/tetratelabs/wazero" {
				version = dep.Version
			}
		}
	}
	return filepath.Join(dir, "wazero-"+version+"-"+runtime.GOARCH+"-"+runtime.GOOS)
}

// readFolder lists the regular files of a folder that may not exist yet.
func readFolder(folder string) ([]fs.DirEntry, error) {
	entries, err := os.ReadDir(folder)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var files []fs.DirEntry
	for _, entry := range entries {
		if entry.Type().IsRegular() {
			files = append(files, entry)
		}
	}
	return files, nil
}

func removeCompiled(path string) error {
	for _, name := range []string{path + digestSuffix, path} {
		if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

func digest(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

func writeByRename(path, content string) error {
	file, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	_, err = file.WriteString(content)
	if err = errors.Join(err, file.Close()); err == nil {
		err = os.Rename(file.Name(), path)
	}
	if err != nil {
		os.Remove(file.Name())
	}
	return err
}
