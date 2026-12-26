package source

import (
	"context"
	"errors"
)

type receiverKey struct{}

// ForReceiver marks stream lookups whose URL another device opens, such as a
// cast device.
func ForReceiver(ctx context.Context) context.Context {
	return context.WithValue(ctx, receiverKey{}, true)
}

// IsForReceiver says ctx was marked with ForReceiver.
func IsForReceiver(ctx context.Context) bool {
	on, _ := ctx.Value(receiverKey{}).(bool)
	return on
}

// ErrNotForReceiver is a stream only this device can open: the server needs a
// certificate or headers no other device has.
var ErrNotForReceiver = errors.New("another device can't open this server's streams")

type changeKey struct{}

// ForChange marks a request that changes something on the server whatever its
// method says, so it is never sent twice.
func ForChange(ctx context.Context) context.Context { return context.WithValue(ctx, changeKey{}, true) }

// IsChange says ctx was marked with ForChange.
func IsChange(ctx context.Context) bool {
	on, _ := ctx.Value(changeKey{}).(bool)
	return on
}
