// Package qtruntimeembed carries libdux-qt-runtime.so.0 inside the dplayer binary
// (the withqtruntime build tag) and extracts it for dlopen.
package qtruntimeembed

import "github.com/duxlabs-dev/dux-go/qtruntime"

// Extract is the qtruntime.Locator for the embedded copy: "" when this build has none.
var Extract qtruntime.Locator = qtruntime.Embedded(libFS, "lib", "dplayer")
