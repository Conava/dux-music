//go:build race

package main

// The race detector slows SQLite some fortyfold.
func init() { orderLength = 3 }
