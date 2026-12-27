package authjs

import (
	"net/netip"
	"strings"
)

// The caps on email sign-in codes, held in the database because the in-memory
// limiters are per Cloud Run instance. They port packages/db's auth-throttle.
const (
	// codesPerIdentifierPerHour is what one network may ask for one address.
	codesPerIdentifierPerHour = 5
	// codesPerIdentifierAllNetworksPerHour bounds one inbox across all networks.
	codesPerIdentifierAllNetworksPerHour = 20
	// The same two over a UTC day, so one address cannot use up the day's mail.
	codesPerIdentifierPerDay            = 15
	codesPerIdentifierAllNetworksPerDay = 60
	// globalCodesPerHour keeps a loop over many addresses from draining the SMTP quota.
	globalCodesPerHour = 300
	// dailyCodesPerDay is the sign-in share of a consumer mailbox that sends about
	// 500 a day, shared with acceptances and reminders.
	dailyCodesPerDay = 400
	// newAddressCodesPerHour is what addresses with no account may use of the
	// deployment's hour, so the rest stays for people who have signed in before.
	newAddressCodesPerHour = 200
	// newAddressCodesPerDay is the same share of the day: made-up addresses cost
	// an attacker nothing, so they cannot spend the half kept for people who
	// have an account.
	newAddressCodesPerDay = dailyCodesPerDay / 2
	// codesPerNetworkPerHour is for addresses with no account: one /24 or /48.
	codesPerNetworkPerHour = 40
	// newAddressCodesPerNetworkPerDay keeps one /24 or /48 to half of the new
	// addresses' share of the day. It is above two full hours at the cap above,
	// for a campus where many first-time people share a network.
	newAddressCodesPerNetworkPerDay = 100
	// codesPerKnownNetworkPerHour is for addresses that have an account, so a
	// venue on one network still gets in without one network taking the hour.
	codesPerKnownNetworkPerHour = 150
	codesPerDomainPerHour       = 20
	codesPerLargeDomainPerHour  = 120

	globalKey     = "*global*"
	dailyKey      = "*daily*"
	newAddressKey = "*global-new*"
	// newDailyKey is the day's share of addresses with no account.
	newDailyKey = "*daily-new*"
	// mailLimitedKey is not a counter: its lock says the mail account is refusing sends.
	mailLimitedKey = "*mail-limited*"
)

// largeMailDomains are the providers most of the world's addresses sit behind.
var largeMailDomains = map[string]bool{
	"gmail.com": true, "googlemail.com": true, "outlook.com": true, "hotmail.com": true, "live.com": true,
	"yahoo.com": true, "icloud.com": true, "me.com": true, "proton.me": true, "protonmail.com": true,
}

func isLargeDomain(domain string) bool {
	return strings.HasSuffix(domain, ".edu") || largeMailDomains[domain]
}

// networkOf is the /24 (IPv4) or /48 (IPv6) a client address belongs to, as a row
// key part. An IPv4 address written as IPv6 is the IPv4 network. Anything
// unreadable shares one bucket, so it cannot be used to dodge the slot.
func networkOf(ip string) string {
	host, _, _ := strings.Cut(strings.TrimSpace(ip), "%")
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return "unknown"
	}
	addr = addr.Unmap()
	if addr.Is4() {
		b := addr.As4()
		return netip.AddrFrom4([4]byte{b[0], b[1], b[2], 0}).String() + "/24"
	}
	b := addr.As16()
	group := func(i int) uint16 { return uint16(b[2*i])<<8 | uint16(b[2*i+1]) }
	return fmtGroups(group(0), group(1), group(2))
}

func fmtGroups(a, b, c uint16) string {
	const hex = "0123456789abcdef"
	var sb strings.Builder
	for i, g := range []uint16{a, b, c} {
		if i > 0 {
			sb.WriteByte(':')
		}
		started := false
		for shift := 12; shift >= 0; shift -= 4 {
			d := (g >> shift) & 0xf
			if d != 0 || started || shift == 0 {
				sb.WriteByte(hex[d])
				started = true
			}
		}
	}
	sb.WriteString("::/48")
	return sb.String()
}

type slot struct {
	key string
	max int32
}

// requesterCodeCaps are the caps a request for a code spends besides the
// address's own and the deployment's: the client's network, when the request
// carried one, and the address's domain. The domain slot, and the network's hour
// at 40, are for addresses with no account: fake addresses at one domain must
// not lock out everyone who signs in there. An address that has an account is
// held to a network bucket of its own instead.
func requesterCodeCaps(identifier, clientIP string, existingUser bool) []slot {
	var caps []slot
	if existingUser {
		if clientIP != "" {
			caps = append(caps, slot{"ip-known:" + networkOf(clientIP), codesPerKnownNetworkPerHour})
		}
		return caps
	}
	if clientIP != "" {
		caps = append(caps, slot{"ip:" + networkOf(clientIP), codesPerNetworkPerHour})
	}
	if at := strings.LastIndex(identifier, "@"); at != -1 {
		if domain := strings.ToLower(identifier[at+1:]); domain != "" {
			max := int32(codesPerDomainPerHour)
			if isLargeDomain(domain) {
				max = codesPerLargeDomainPerHour
			}
			caps = append(caps, slot{"domain:" + domain, max})
		}
	}
	return caps
}
