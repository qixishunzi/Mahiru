// Package web embeds the compiled frontend (web/dist) into the panel binary.
package web

import "embed"

// Dist contains the built single page application. Run `npm run build` in
// web/ to populate it; an empty directory still compiles.
//
//go:embed all:dist
var Dist embed.FS
