// Package web holds the built frontend.
package web

import "embed"

// Build is the output of `npm run build`. Only .gitkeep is there until the first build.
//
//go:embed all:build
var Build embed.FS
