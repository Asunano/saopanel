// Package web exposes the built single-page application to the Go binary.
//
// The frontend is compiled by Vite into dist/ and embedded at build time, so a
// release is one file: no node_modules, no separate static directory, nothing
// to lose during a copy.
package web

import "embed"

//go:embed all:dist
var Dist embed.FS
