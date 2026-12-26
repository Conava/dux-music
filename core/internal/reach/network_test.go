package reach

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTheNetworkIsReadFromTheDefaultGateway(t *testing.T) {
	const head = "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\n"
	const arpHead = "IP address       HW type     Flags       HW address            Mask     Device\n"
	for name, tc := range map[string]struct{ route, arp, want string }{
		"home": {head + "wlan0\t00000000\t0101A8C0\t0003\t0\t0\t600\t00000000\n",
			arpHead + "192.168.1.1      0x1         0x2         aa:bb:cc:dd:ee:ff     *        wlan0\n", "aa:bb:cc:dd:ee:ff"},
		"the lower metric wins": {head + "wlan0\t00000000\t0101A8C0\t0003\t0\t0\t600\t00000000\neth0\t00000000\t0100000A\t0003\t0\t0\t100\t00000000\n",
			arpHead + "192.168.1.1 0x1 0x2 aa:aa:aa:aa:aa:aa * wlan0\n10.0.0.1 0x1 0x2 bb:bb:bb:bb:bb:bb * eth0\n", "bb:bb:bb:bb:bb:bb"},
		"no default route": {head + "wlan0\t0001A8C0\t00000000\t0001\t0\t0\t600\t00FFFFFF\n", arpHead, ""},
		"a tunnel":         {head + "wg0\t00000000\t00000000\t0001\t0\t0\t50\t00000000\n", arpHead, ""},
		"not answered yet": {head + "wlan0\t00000000\t0101A8C0\t0003\t0\t0\t600\t00000000\n",
			arpHead + "192.168.1.1 0x1 0x0 00:00:00:00:00:00 * wlan0\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			gateway, device := defaultGateway(tc.route)
			assert.Equal(t, tc.want, hardwareAddress(tc.arp, gateway, device))
		})
	}
}
