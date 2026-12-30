// Package i18n gives the sentences of the interface to the commands of the terminal: each one is written once.
package i18n

import _ "embed"

//go:embed fr.json
var FR []byte

//go:embed en.json
var EN []byte
