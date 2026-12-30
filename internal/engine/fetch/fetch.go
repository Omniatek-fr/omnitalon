// Package fetch télécharge un fichier avec reprise et contrôle d'empreinte, et décompresse une archive sans
// jamais écrire hors du dossier prévu.
package fetch

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/engine/proto"
)

// Progress reçoit les octets reçus et le total attendu (0 s'il est inconnu).
type Progress func(done, total int64)

// ErrDigest : le fichier reçu n'a pas l'empreinte attendue. Le fichier partiel est retiré.
var ErrDigest = errors.New("empreinte différente")

// Backoff : attentes entre deux essais après une coupure ou une erreur du serveur.
var Backoff = []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 32 * time.Second}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type permanent struct{ error }

// HTTPError : réponse du serveur qui ne se règle pas en réessayant tout de suite (4xx, ou 503 avec Retry-After).
type HTTPError struct {
	Code       int
	Body       string
	RetryAfter bool
}

func (e *HTTPError) Error() string {
	if e.Body != "" {
		return fmt.Sprintf("HTTP %d : %s", e.Code, e.Body)
	}
	return fmt.Sprintf("HTTP %d", e.Code)
}

func httpError(resp *http.Response) *HTTPError {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
	return &HTTPError{Code: resp.StatusCode, Body: strings.TrimSpace(string(b)), RetryAfter: resp.Header.Get("Retry-After") != ""}
}

// Download écrit dest+".part", reprend avec Range si le fichier partiel existe, contrôle taille et empreinte,
// puis renomme. want.SHA256 vide : refus, une empreinte est toujours exigée.
func Download(ctx context.Context, c *http.Client, url string, hdr http.Header, dest string, want proto.File, p Progress) error {
	if want.SHA256 == "" {
		return errors.New("empreinte attendue absente : téléchargement refusé")
	}
	if fi, err := os.Stat(dest); err == nil && (want.Size == 0 || fi.Size() == want.Size) {
		if s, err := fileSHA256(dest); err == nil && s == want.SHA256 {
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	expected := want.SHA256
	part := dest + ".part"
	// Fichier partiel déjà complet (arrêt entre la fin et le renommage) : on contrôle avant de redemander.
	if fi, err := os.Stat(part); err == nil && want.Size > 0 && fi.Size() >= want.Size {
		if s, err := fileSHA256(part); err == nil && fi.Size() == want.Size && s == expected {
			return os.Rename(part, dest)
		}
		os.Remove(part)
	}
	fails := 0 // essais sans aucun octet reçu ; remis à zéro dès qu'un essai avance
	for {
		if fails > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(Backoff[min(fails, len(Backoff))-1]):
			}
		}
		done, got, err := attempt(ctx, c, url, hdr, dest, want.Size, p)
		if err != nil && want.Size > 0 && done >= want.Size {
			err = nil // tout est reçu, la coupure est venue après : l'empreinte tranchera
		}
		if err == nil && want.Size > 0 && done < want.Size {
			err = fmt.Errorf("fichier incomplet : %d octets sur %d", done, want.Size)
		}
		if err == nil {
			break
		}
		var perm permanent
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.As(err, &perm) {
			return perm.error
		}
		if got > 0 {
			fails = 1
		} else if fails++; fails > len(Backoff) {
			return err
		}
	}
	got, err := fileSHA256(part)
	if err != nil {
		return err
	}
	if got != expected {
		os.Remove(part)
		return fmt.Errorf("%s : %w (reçu %s, attendu %s)", filepath.Base(dest), ErrDigest, got[:12], expected[:min(12, len(expected))])
	}
	return os.Rename(part, dest)
}

func attempt(ctx context.Context, c *http.Client, url string, hdr http.Header, dest string, size int64, p Progress) (done, got int64, err error) {
	part := dest + ".part"
	var offset int64
	if fi, err := os.Stat(part); err == nil {
		offset = fi.Size()
	}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return 0, 0, permanent{err}
	}
	for k, v := range hdr {
		req.Header[k] = v
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, err := c.Do(req)
	if err != nil {
		return offset, 0, err
	}
	defer resp.Body.Close()
	flag := os.O_CREATE | os.O_WRONLY
	switch {
	case resp.StatusCode == http.StatusPartialContent && offset > 0:
		flag |= os.O_APPEND
	case resp.StatusCode == http.StatusOK:
		flag |= os.O_TRUNC
		offset = 0
	case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable:
		os.Remove(part)
		return 0, 0, fmt.Errorf("reprise refusée par le serveur : nouvel essai depuis le début")
	case resp.StatusCode == http.StatusServiceUnavailable && resp.Header.Get("Retry-After") != "":
		return offset, 0, permanent{httpError(resp)}
	case resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests:
		return offset, 0, fmt.Errorf("serveur : HTTP %d", resp.StatusCode)
	default:
		return offset, 0, permanent{httpError(resp)}
	}
	f, err := os.OpenFile(part, flag, 0o644)
	if err != nil {
		return offset, 0, permanent{err}
	}
	defer f.Close()
	done = offset
	total := size
	if total == 0 && resp.ContentLength > 0 {
		total = offset + resp.ContentLength
	}
	buf := make([]byte, 1<<20)
	tick := time.Now()
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := f.Write(buf[:n]); err != nil {
				return done, got, permanent{err}
			}
			done += int64(n)
			got += int64(n)
			if p != nil && time.Since(tick) >= time.Second {
				p(done, total)
				tick = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return done, got, rerr
		}
	}
	if p != nil {
		p(done, total)
	}
	return done, got, nil
}

// inside rend le chemin de name sous root, ou une erreur si name sort de root.
func inside(root, name string) (string, error) {
	n := filepath.FromSlash(strings.ReplaceAll(name, "\\", "/"))
	if filepath.IsAbs(n) || strings.HasPrefix(name, "/") || filepath.VolumeName(n) != "" {
		return "", fmt.Errorf("archive : chemin absolu refusé : %q", name)
	}
	for _, seg := range strings.Split(filepath.ToSlash(n), "/") {
		if seg == ".." {
			return "", fmt.Errorf("archive : chemin qui sort du dossier refusé : %q", name)
		}
	}
	return filepath.Join(root, n), nil
}

func linkOK(root, entry, target string) error {
	if filepath.IsAbs(target) || strings.HasPrefix(target, "/") {
		return fmt.Errorf("archive : lien vers un chemin absolu refusé : %q", entry)
	}
	full := filepath.Join(filepath.Dir(filepath.Join(root, filepath.FromSlash(entry))), filepath.FromSlash(target))
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("archive : lien qui sort du dossier refusé : %q", entry)
	}
	return nil
}

// Extract décompresse un .zip ou un .tar.gz dans destDir. Toutes les entrées sont vérifiées avant d'écrire.
func Extract(archive, destDir string) error {
	switch {
	case strings.HasSuffix(archive, ".zip"):
		return extractZip(archive, destDir)
	case strings.HasSuffix(archive, ".tar.gz"), strings.HasSuffix(archive, ".tgz"):
		if err := walkTar(archive, destDir, false); err != nil {
			return err
		}
		return walkTar(archive, destDir, true)
	}
	return fmt.Errorf("archive de type inconnu : %s", filepath.Base(archive))
}

// openRoot ouvre destDir comme racine : toute écriture qui sortirait du dossier (lien compris) est refusée par Go.
func openRoot(destDir string) (*os.Root, error) {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return nil, err
	}
	return os.OpenRoot(destDir)
}

func rel(name string) string {
	return filepath.Clean(filepath.FromSlash(strings.ReplaceAll(name, "\\", "/")))
}

func extractZip(archive, root string) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		if _, err := inside(root, f.Name); err != nil {
			return err
		}
		if f.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("archive : lien symbolique refusé dans un zip : %q", f.Name)
		}
	}
	r, err := openRoot(root)
	if err != nil {
		return err
	}
	defer r.Close()
	for _, f := range z.File {
		name := rel(f.Name)
		if f.FileInfo().IsDir() {
			if err := r.MkdirAll(name, 0o755); err != nil {
				return err
			}
			continue
		}
		if d := filepath.Dir(name); d != "." {
			if err := r.MkdirAll(d, 0o755); err != nil {
				return err
			}
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		err = writeFile(r, name, rc, f.Mode().Perm()|0o600)
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func writeFile(r *os.Root, name string, src io.Reader, mode os.FileMode) error {
	if fi, err := r.Lstat(name); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("archive : un fichier remplacerait un lien : %q", name)
	}
	w, err := r.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, src); err != nil {
		w.Close()
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return r.Chmod(name, mode)
}

func walkTar(archive, root string, write bool) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	g, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	var r *os.Root
	if write {
		if r, err = openRoot(root); err != nil {
			return err
		}
		defer r.Close()
	}
	tr := tar.NewReader(g)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := inside(root, h.Name); err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeSymlink:
			if err := linkOK(root, h.Name, h.Linkname); err != nil {
				return err
			}
		case tar.TypeLink:
			if _, err := inside(root, h.Linkname); err != nil {
				return err
			}
		case tar.TypeDir, tar.TypeReg:
		default:
			continue // fichiers spéciaux ignorés
		}
		if !write {
			continue
		}
		name := rel(h.Name)
		if d := filepath.Dir(name); d != "." {
			if err := r.MkdirAll(d, 0o755); err != nil {
				return fmt.Errorf("archive : %q : %w", h.Name, err)
			}
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = r.MkdirAll(name, 0o755)
		case tar.TypeReg:
			err = writeFile(r, name, tr, os.FileMode(h.Mode).Perm()|0o600)
		case tar.TypeSymlink:
			r.Remove(name)
			err = r.Symlink(h.Linkname, name)
		case tar.TypeLink:
			r.Remove(name)
			err = r.Link(rel(h.Linkname), name)
		}
		if err != nil {
			return fmt.Errorf("archive : %q : %w", h.Name, err)
		}
	}
}

// FindServer rend le chemin de llama-server (ou llama-server.exe) le moins profond sous dir.
func FindServer(dir string) (string, error) {
	best, depth := "", 1<<30
	filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return nil
		}
		if n := e.Name(); n == "llama-server" || n == "llama-server.exe" {
			if d := strings.Count(p, string(filepath.Separator)); d < depth {
				best, depth = p, d
			}
		}
		return nil
	})
	if best == "" {
		return "", fmt.Errorf("llama-server introuvable dans %s", dir)
	}
	return best, nil
}
