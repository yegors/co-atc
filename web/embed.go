// Package web holds the browser interface, built into the program.
package web

import "embed"

//go:embed index.html style.css js fonts
var Files embed.FS
