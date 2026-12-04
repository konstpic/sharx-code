// Package wiki contains the operator guides shipped with the panel.
package wiki

import "embed"

//go:embed en/[0-9][0-9]-*.md ru/[0-9][0-9]-*.md
var Chapters embed.FS
