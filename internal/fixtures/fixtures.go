// Package fixtures embeds the responses saved from the integration VM
// (2026-11-26, keys masked) so mock mode needs no files next to the binary.
package fixtures

import (
	"embed"
	"io/fs"
)

//go:embed data/*.json
var data embed.FS

// FS returns the embedded fixture files at their base names.
func FS() fs.FS {
	sub, err := fs.Sub(data, "data")
	if err != nil {
		panic(err)
	}
	return sub
}
