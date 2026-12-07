// Package web exposes the embedded static assets served by the API.
package web

import "embed"

//go:embed static
var Static embed.FS
