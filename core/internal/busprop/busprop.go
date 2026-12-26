// Package busprop sets properties exported on the session bus.
package busprop

import (
	"runtime"

	"github.com/godbus/dbus/v5/prop"
)

// Set is SetMust for a bus that can go away at any moment, as at logout:
// a change nobody can hear any more is dropped instead of ending the process.
func Set(p *prop.Properties, iface, name string, v any) {
	defer func() {
		switch err := recover().(type) {
		case nil:
		case runtime.Error:
			panic(err) // a property that was never exported
		case error:
		default:
			panic(err)
		}
	}()
	p.SetMust(iface, name, v)
}
