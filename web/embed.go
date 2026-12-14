// Package web embeds the client served by ATLAS.
package web

import "embed"

// Files contains the browser entry point, modules, styles and dice resources.
//
//go:embed *.html *.js *.txt rules/palette.json */*.js */*.css dice-assets
var Files embed.FS
