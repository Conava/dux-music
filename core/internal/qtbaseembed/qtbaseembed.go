// Package qtbaseembed carries libdux-qt-base.so.0 inside the dplayer binary
// (the withqtbase build tag) and extracts it for dlopen.
package qtbaseembed

import "github.com/duxlabs-dev/dux-go/qtbase"

// Extract is the qtbase.Locator for the embedded copy: "" when this build has none.
var Extract qtbase.Locator = qtbase.Embedded(libFS, "lib", "dplayer")
