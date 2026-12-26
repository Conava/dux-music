package reach

import (
	"encoding/binary"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// sharedPrefixes start the addresses router pairs answer with (VRRP, HSRP,
// GLBP). They are made of a group number, so unrelated networks have the same.
var sharedPrefixes = []string{"00:00:5e:00:01:", "00:00:0c:07:ac:", "00:00:0c:9f:f", "00:07:b4:00:"}

func shared(mac string) bool {
	return slices.ContainsFunc(sharedPrefixes, func(p string) bool { return strings.HasPrefix(mac, p) })
}

// CurrentNetwork names the network this device is on by the hardware address of
// its default gateway, "" when it can't tell, as on a VPN or IPv6 alone.
var CurrentNetwork = func() string {
	read := func(path string) string {
		data, _ := os.ReadFile(path)
		return string(data)
	}
	gateway, device := defaultGateway(read("/proc/net/route"))
	if gateway == "" {
		return ""
	}
	mac := hardwareAddress(read("/proc/net/arp"), gateway, device)
	if mac == "" {
		// The kernel asks for the address once something is sent there.
		if conn, err := net.DialTimeout("udp", net.JoinHostPort(gateway, "9"), time.Second); err == nil {
			_, _ = conn.Write([]byte{0})
			_ = conn.Close()
			time.Sleep(100 * time.Millisecond)
			mac = hardwareAddress(read("/proc/net/arp"), gateway, device)
		}
	}
	if shared(mac) {
		return ""
	}
	return mac
}

// defaultGateway reads /proc/net/route: the gateway of the default route with
// the lowest metric, and its device.
func defaultGateway(table string) (gateway, device string) {
	best := -1
	for line := range strings.Lines(table) {
		f := strings.Fields(line)
		if len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		flags, e1 := strconv.ParseUint(f[3], 16, 16)
		raw, e2 := strconv.ParseUint(f[2], 16, 32)
		metric, e3 := strconv.Atoi(f[6])
		// 0x1 is up, 0x2 goes through a gateway.
		if e1 != nil || e2 != nil || e3 != nil || flags&3 != 3 || best >= 0 && metric >= best {
			continue
		}
		// The kernel prints the address as the machine stores it.
		ip := make(net.IP, 4)
		binary.NativeEndian.PutUint32(ip, uint32(raw))
		best, gateway, device = metric, ip.String(), f[0]
	}
	return gateway, device
}

// hardwareAddress reads /proc/net/arp, "" while ip has no answer there.
func hardwareAddress(table, ip, device string) string {
	for line := range strings.Lines(table) {
		f := strings.Fields(line)
		// Flag 0x2 marks an entry that was answered.
		if len(f) < 6 || f[0] != ip || f[5] != device {
			continue
		}
		if flags, err := strconv.ParseUint(strings.TrimPrefix(f[2], "0x"), 16, 16); err != nil || flags&2 == 0 {
			continue
		}
		return f[3]
	}
	return ""
}
