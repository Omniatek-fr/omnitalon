// Command assets downloads CPython for WebAssembly, checks it and produces the files embedded by internal/sandbox.
// Run it from the root of the repository: go run ./tools/assets
package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
)

const (
	pythonURL    = "https://github.com/brettcannon/cpython-wasi-build/releases/download/v3.14.11/python-3.14.11-wasi_sdk-24.zip"
	pythonSHA256 = "b14b2a33a64ab8b48cc21ab0fcc87d6164de8b60edb174d75a031ccea5112a81"
	maxDownload  = 256 << 20
	assetsDir    = "internal/sandbox/assets"
)

func main() {
	log.SetFlags(0)
	if err := run(); err != nil {
		log.Fatal("assets: ", err)
	}
}

func run() error {
	data, err := download(pythonURL, pythonSHA256)
	if err != nil {
		return err
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		return err
	}
	wasm := filepath.Join(assetsDir, "python.wasm.gz")
	if err := packWasm(archive, "python.wasm", wasm); err != nil {
		return err
	}
	stdlib := filepath.Join(assetsDir, "stdlib.zip")
	if err := packStdlib(archive, stdlib); err != nil {
		return err
	}
	for _, name := range []string{wasm, stdlib} {
		info, err := os.Stat(name)
		if err != nil {
			return err
		}
		fmt.Printf("%s: %d bytes\n", name, info.Size())
	}
	return nil
}

func download(url, wantSHA256 string) ([]byte, error) {
	resp, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxDownload))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != wantSHA256 {
		return nil, fmt.Errorf("%s: SHA-256 is %s, want %s", url, got, wantSHA256)
	}
	return data, nil
}

func packWasm(archive fs.FS, name, target string) error {
	data, err := fs.ReadFile(archive, name)
	if err != nil {
		return err
	}
	if data, err = stripDebug(data); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	var packed bytes.Buffer
	w, err := gzip.NewWriterLevel(&packed, gzip.BestCompression)
	if err != nil {
		return err
	}
	if _, err := w.Write(data); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return os.WriteFile(target, packed.Bytes(), 0o644)
}

// stripDebug removes the .debug_* custom sections of a WebAssembly module: three quarters of CPython, and no effect on
// what runs. A module is an 8-byte header, then sections: an id, a size in LEB128, a content. Id 0 is a custom section,
// whose content starts with its name.
func stripDebug(module []byte) ([]byte, error) {
	if !bytes.HasPrefix(module, []byte("\x00asm\x01\x00\x00\x00")) {
		return nil, errors.New("not a WebAssembly module")
	}
	kept, rest := bytes.Clone(module[:8]), module[8:]
	for len(rest) > 0 {
		content, end, err := sized(rest, 1)
		if err != nil {
			return nil, err
		}
		if rest[0] == 0 {
			name, _, err := sized(content, 0)
			if err != nil {
				return nil, err
			}
			if bytes.HasPrefix(name, []byte(".debug_")) {
				rest = rest[end:]
				continue
			}
		}
		kept, rest = append(kept, rest[:end]...), rest[end:]
	}
	return kept, nil
}

// sized reads a LEB128 size at start, then that many bytes. end is the index after them.
func sized(data []byte, start int) (content []byte, end int, err error) {
	size, n := binary.Uvarint(data[start:])
	if n <= 0 || size > uint64(len(data)-start-n) {
		return nil, 0, errors.New("truncated WebAssembly module")
	}
	start += n
	return data[start : start+int(size)], start + int(size), nil
}

func packStdlib(archive fs.FS, target string) error {
	dir, err := os.MkdirTemp("", "omnitalon-assets-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := os.CopyFS(dir, archive); err != nil {
		return err
	}
	cmd := exec.Command("uv", "run", "--no-project", "--python", "3.14", "tools/stdlib.py",
		filepath.Join(dir, "lib", "python3.14"), target)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}
