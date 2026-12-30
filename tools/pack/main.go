// Command pack writes an archive to give to users: the same input gives the same bytes.
//
//	go run ./tools/pack <out.zip|out.tar.gz> <folder> <unix time> <file or folder[=name]>...
//
// Everything goes under <folder>. A file is executable in the archive when it is executable on disk (the programs, the
// install scripts), or when it is the first path and not a folder.
package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) < 5 {
		log.Fatal("usage: pack <out.zip|out.tar.gz> <folder> <unix time> <file or folder[=name]>...")
	}
	if err := run(os.Args[1], os.Args[2], os.Args[3], os.Args[4:]); err != nil {
		log.Fatal("pack: ", err)
	}
}

func run(out, folder, seconds string, sources []string) error {
	unix, err := strconv.ParseInt(seconds, 10, 64)
	if err != nil {
		return err
	}
	when := time.Unix(unix, 0).UTC()
	file, err := os.Create(out)
	if err != nil {
		return err
	}
	defer file.Close()

	var add func(name string, mode int64, data []byte) error
	var end func() error
	switch {
	case strings.HasSuffix(out, ".zip"):
		w := zip.NewWriter(file)
		end = w.Close
		add = func(name string, mode int64, data []byte) error {
			header := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: when}
			header.SetMode(fs.FileMode(mode))
			entry, err := w.CreateHeader(header)
			if err != nil {
				return err
			}
			_, err = entry.Write(data)
			return err
		}
	case strings.HasSuffix(out, ".tar.gz"):
		gz, err := gzip.NewWriterLevel(file, gzip.BestCompression)
		if err != nil {
			return err
		}
		w := tar.NewWriter(gz)
		end = func() error { return errors.Join(w.Close(), gz.Close()) }
		add = func(name string, mode int64, data []byte) error {
			if err := w.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(data)), ModTime: when, Format: tar.FormatPAX}); err != nil {
				return err
			}
			_, err := w.Write(data)
			return err
		}
	default:
		return errors.New("the archive must be a .zip or a .tar.gz")
	}

	for i, source := range sources {
		from, name, renamed := strings.Cut(source, "=")
		if !renamed {
			name = filepath.ToSlash(from)
		}
		err := filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error { // in lexical order
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(from, p)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			mode := int64(0o644)
			if (i == 0 && from == p) || info.Mode()&0o111 != 0 {
				mode = 0o755
			}
			return add(path.Join(folder, name, filepath.ToSlash(rel)), mode, data)
		})
		if err != nil {
			return err
		}
	}
	return errors.Join(end(), file.Sync())
}
