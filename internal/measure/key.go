package measure

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// Key identifies the configuration: the same measures are expected from the same key. It ignores where the files are.
func (c Config) Key() string {
	c.Files = nil
	if len(c.Sampling) == 0 {
		c.Sampling = nil
	}
	if len(c.Settings) == 0 {
		c.Settings = nil
	}
	if len(c.Args) == 0 {
		c.Args = nil
	}
	return digest(c)
}

func digest(c Config) string {
	data, err := json.Marshal(c) // the names of a map are sorted
	if err != nil {
		panic(err) // Sampling holds only what JSON gave
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}
