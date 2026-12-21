// Package web embeds the client served by ATLAS.
package web

import "embed"

// Files contains the browser entry point, modules, styles and dice resources.
//
//go:embed *.html *.js *.txt rules/palette.json */*.js */*.css library/atlas-glass-*.svg dice-assets session/cover-*.webp
var Files embed.FS
