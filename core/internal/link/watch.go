package link

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"os"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
)

// A change of network comes as a burst of events; look once it settles.
const settle = 500 * time.Millisecond

// Network is what this machine has of a network at one moment.
type Network struct {
	Default Address
	// Local are the addresses its interfaces have.
	Local map[netip.Addr]bool
}

// ReadNetwork reads the Network as it is now.
func ReadNetwork() (Network, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return Network{}, err
	}
	n := Network{Default: localAddress(), Local: map[netip.Addr]bool{}}
	for _, a := range addrs {
		if p, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(p.IP); ok {
				n.Local[plain(ip)] = true
			}
		}
	}
	return n, nil
}

// Change is what Watch saw.
type Change struct {
	// Moved says the way out is another one, or came back.
	Moved bool
	// Offline says there is no way out, as on a network without internet.
	Offline bool
	// Dropped counts the connections closed because their address is gone,
	// and Gone says whether an address is.
	Dropped int
	Gone    func(netip.Addr) bool
}

// Watch reads the network after each burst of events until ctx ends. Once
// online, it closes the connections whose address is gone and calls onChange
// if the way out changed or an address went. A bridge or a container's link
// coming up changes neither.
func Watch(ctx context.Context, events <-chan struct{}, read func() (Network, error), onChange func(Change)) {
	seen, err := read()
	if err != nil {
		log.Warnf("watch network: %v", err)
	}
	offline := seen.Default.none()
	var due <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-events:
			if !ok {
				return
			}
			if due == nil {
				due = time.After(settle)
			}
			continue
		case <-due:
			due = nil
		}
		now, err := read()
		if err != nil {
			log.Warnf("watch network: %v", err)
			continue
		}
		gone := func(a netip.Addr) bool { return !now.Local[a] }
		vanished := false
		for a := range seen.Local {
			vanished = vanished || gone(a)
		}
		// A network without internet has no way out and servers all the same.
		if now.Default.none() {
			offline, seen.Local = true, now.Local
			if vanished {
				if n := Drop(gone); n > 0 {
					onChange(Change{Offline: true, Dropped: n, Gone: gone})
				}
			}
			continue
		}
		moved := offline || !seen.Default.none() && seen.Default.moved(now.Default)
		if !moved {
			now.Default = seen.Default.merge(now.Default)
		}
		seen, offline = now, false
		if !moved && !vanished {
			continue
		}
		c := Change{Moved: moved, Dropped: Drop(gone), Gone: gone}
		if tr, ok := http.DefaultTransport.(*http.Transport); ok && moved {
			tr.CloseIdleConnections()
		}
		onChange(c)
	}
}

// Events sends one value or more after the kernel changed a link, an address or
// a route, until ctx ends. Netlink needs no privileges and no network service.
func Events(ctx context.Context) <-chan struct{} {
	events := make(chan struct{}, 1)
	// The rtnetlink multicast groups of links, and IPv4 and IPv6 addresses
	// and routes.
	const groups = 0x1 | 0x10 | 0x40 | 0x100 | 0x400
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC|syscall.SOCK_NONBLOCK, syscall.NETLINK_ROUTE)
	if err == nil {
		if err = syscall.Bind(fd, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK, Groups: groups}); err != nil {
			_ = syscall.Close(fd)
		}
	}
	if err != nil {
		log.Warnf("changes of network go unnoticed until a request fails: %v", err)
		return events
	}
	// Non-blocking, so that Close ends the read.
	f := os.NewFile(uintptr(fd), "netlink")
	context.AfterFunc(ctx, func() { _ = f.Close() })
	go func() {
		buf := make([]byte, 64<<10)
		for {
			// What changed is read afresh, so the message itself doesn't matter;
			// neither does losing some when the buffer overflows.
			_, err := f.Read(buf)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				time.Sleep(settle)
			}
			select {
			case events <- struct{}{}:
			default:
			}
		}
	}()
	return events
}
