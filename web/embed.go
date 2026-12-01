package web

import (
	"embed"
	"io/fs"
)

//go:embed index.html mobile.html scanner.html manifest.json static/* static/vendor/*
var rawFS embed.FS

// Assets returns the embedded web UI filesystem.
func Assets() fs.FS {
	return rawFS
}
