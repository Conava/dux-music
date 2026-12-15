//go:build race

package history

// The race detector slows queries by an order of magnitude, so the time
// budgets only apply to a normal build.
const raceDetector = true
