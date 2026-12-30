package models

import "path/filepath"

func parent(d string) string { return filepath.Dir(d) }
