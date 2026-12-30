package models

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

//go:embed models.json
var listJSON []byte

// List is the dated list shipped inside the program.
type List struct {
	Format        int     `json:"format"`
	Date          string  `json:"date"`
	LlamaCPPBuild int     `json:"llamacpp_reference"` // the build the list was checked against
	Offers        []Offer `json:"offers"`
}

// Load returns the offers of the embedded list, those hidden by an old engine included (see Pick). An unknown
// field, a missing digest or an unsafe path is an error.
func Load() ([]Offer, error) {
	l, err := parse(listJSON)
	return l.Offers, err
}

// Date is the date of the embedded list.
func Date() string {
	l, _ := parse(listJSON)
	return l.Date
}

func parse(b []byte) (List, error) {
	var l List
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		return List{}, fmt.Errorf("models list: %w", err)
	}
	if l.Format != 1 {
		return List{}, fmt.Errorf("models list: format %d is unknown", l.Format)
	}
	ids := map[string]bool{}
	for _, o := range l.Offers {
		if err := o.check(); err != nil {
			return List{}, fmt.Errorf("models list: %s: %w", o.ID, err)
		}
		if ids[o.ID] {
			return List{}, fmt.Errorf("models list: %s appears twice", o.ID)
		}
		ids[o.ID] = true
	}
	return l, nil
}

var (
	reRevision = regexp.MustCompile(`^[0-9a-f]{40}$`)
	reDigest   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	reRepo     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

func (o Offer) check() error {
	switch {
	case o.ID == "" || o.Name == "" || o.Quant == "" || o.Arch == "":
		return errors.New("id, name, quant or arch is missing")
	case !reRepo.MatchString(o.Repo):
		return fmt.Errorf("repository %q", o.Repo)
	case !reRevision.MatchString(o.Revision):
		return errors.New("revision is not a commit of 40 characters")
	case len(o.Files) == 0 || o.Files[0].Role != "weights":
		return errors.New("the first file must be the weights")
	case o.License.ID == "" || o.License.URL == "":
		return errors.New("license is missing")
	case o.CtxTrain <= 0 || o.MinBuild < 0:
		return errors.New("ctx_train or min_build")
	case o.Thinking != "switchable" && o.Thinking != "always" && o.Thinking != "none":
		return fmt.Errorf("thinking %q", o.Thinking)
	case !strings.HasPrefix(o.Reason, "reason."):
		return errors.New("reason key is missing")
	case len(o.Sampling) == 0:
		return errors.New("sampling is missing")
	}
	for k := range o.Sampling {
		if !samplingKeys[k] {
			return fmt.Errorf("sampling key %q is not one the engine takes", k)
		}
	}
	for _, f := range o.Files {
		if err := f.check(); err != nil {
			return err
		}
	}
	return nil
}

// samplingKeys are the names the engine command line knows.
var samplingKeys = map[string]bool{"temp": true, "top_p": true, "top_k": true, "min_p": true, "presence_penalty": true, "repeat_penalty": true}

func (f File) check() error {
	switch {
	case f.Size <= 0:
		return fmt.Errorf("%s: size is missing", f.Path)
	case !reDigest.MatchString(f.SHA256):
		return fmt.Errorf("%s: digest is missing", f.Path)
	case f.Role != "weights" && f.Role != "disk_table":
		return fmt.Errorf("%s: role %q", f.Path, f.Role)
	}
	return safePath(f.Path)
}

// safePath refuses a path that leaves the folder of its repository.
func safePath(p string) error {
	if p == "" || strings.ContainsAny(p, "\\:") || strings.HasPrefix(p, "/") {
		return fmt.Errorf("path %q is not allowed", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("path %q is not allowed", p)
		}
	}
	return nil
}
