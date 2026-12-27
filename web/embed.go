// Package web holds the browser interface, built into the binary.
package web

import "embed"

//go:embed index.html app.js style.css
var Files embed.FS
