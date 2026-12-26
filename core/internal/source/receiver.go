package source

import (
	"context"
	"errors"
	"net/netip"
	"net/url"
	"path/filepath"
	"strings"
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

// HomeNetwork is a plain-http URL whose host is on the home network: a
// private (RFC 1918 or IPv6 ULA), link-local or loopback address, or a
// .local name. Names aren't resolved.
func HomeNetwork(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
	}
	return strings.HasSuffix(host, ".local") || host == "localhost"
}

// ReceiverGets says whether a stream may be given to another device: a file,
// which is sent from here, https, or plain http on the home network.
func ReceiverGets(url string) bool {
	return filepath.IsAbs(url) || strings.HasPrefix(url, "https://") || HomeNetwork(url)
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
