// Package configs embeds the data files next to it, so the built binaries
// don't need them on disk. It exists only because go:embed can't reach
// files outside its own directory tree.
package configs

import _ "embed"

//go:embed ajp_cities.txt
var AJPCities string
