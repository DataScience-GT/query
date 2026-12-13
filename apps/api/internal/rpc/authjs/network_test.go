// ports: networkOf in packages/db/src/services/auth-throttle.ts
package authjs

import "testing"

func TestNetworkOf(t *testing.T) {
	for ip, want := range map[string]string{
		"203.0.113.77":          "203.0.113.0/24",
		" 203.0.113.77 ":        "203.0.113.0/24",
		"::ffff:203.0.113.77":   "203.0.113.0/24",
		"2001:db8:abcd:12::1":   "2001:db8:abcd::/48",
		"2001:0DB8:0:0:0:0:0:1": "2001:db8:0::/48",
		"fe80::1%eth0":          "fe80:0:0::/48",
		"unknown":               "unknown",
		"":                      "unknown",
		"999.1.1.1":             "unknown",
	} {
		if got := networkOf(ip); got != want {
			t.Errorf("networkOf(%q) = %q, want %q", ip, got, want)
		}
	}
}
