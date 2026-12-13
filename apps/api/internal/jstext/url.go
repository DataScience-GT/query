package jstext

import (
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

// URLProtocol is the protocol of s, such as "https:", when new URL(s) parses it,
// and false when it throws. It follows the WHATWG URL parser for an absolute
// URL, which is what z.string().url() accepts, and not net/url, which parses
// "//host" and "host/path" as URLs and refuses control characters the browser
// drops. One part is approximate: a non-ASCII host is accepted without the IDNA
// check. Nothing here normalises: the scheme is all it reports, and a caller that
// refuses a scheme refuses it the way the browser reads it, so "java\nscript:"
// is javascript:.
func URLProtocol(s string) (string, bool) {
	s = strings.TrimFunc(s, func(r rune) bool { return r <= ' ' })
	s = strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(s)
	i := strings.IndexByte(s, ':')
	if i < 1 || !isASCIILetter(s[0]) || strings.IndexFunc(s[:i], func(r rune) bool { return !isSchemeChar(r) }) >= 0 {
		return "", false
	}
	scheme, rest := strings.ToLower(s[:i]), s[i+1:]
	protocol := scheme + ":"

	if scheme == "file" {
		return protocol, fileHostOK(rest)
	}
	special := scheme == "http" || scheme == "https" || scheme == "ws" || scheme == "wss" || scheme == "ftp"
	switch {
	case special:
		rest = strings.TrimLeft(rest, `/\`)
	case strings.HasPrefix(rest, "//"):
		rest = rest[2:]
	default:
		// An opaque path, or a path with no host: nothing in it can fail.
		return protocol, true
	}
	end := strings.IndexAny(rest, `/?#`)
	if special {
		end = strings.IndexAny(rest, `/\?#`)
	}
	if end < 0 {
		end = len(rest)
	}
	return protocol, authorityOK(rest[:end], special)
}

func isASCIILetter(b byte) bool { return b|0x20 >= 'a' && b|0x20 <= 'z' }

func isSchemeChar(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '+' || r == '-' || r == '.'
}

// authorityOK checks "user:pass@host:port" the way the URL parser does.
func authorityOK(authority string, special bool) bool {
	hasCredentials := false
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		authority, hasCredentials = authority[at+1:], true
	}
	host, hasPort := authority, false
	// The last colon outside an IPv6 literal starts the port.
	if colon := strings.LastIndexByte(authority, ':'); colon >= 0 && !strings.HasSuffix(authority, "]") {
		var port string
		host, port, hasPort = authority[:colon], authority[colon+1:], true
		if port != "" {
			n, err := strconv.Atoi(port)
			if err != nil || n > 65535 || strings.TrimLeft(port, "0123456789") != "" {
				return false
			}
		}
	}
	if host == "" {
		// A special URL needs a host, and any URL with credentials or a port does.
		return !special && !hasCredentials && !hasPort
	}
	return hostOK(host, special)
}

// fileHostOK checks what follows "file:". A file URL takes no credentials and no
// port, and a drive letter is a path, not a host.
func fileHostOK(rest string) bool {
	if len(rest) < 2 || !strings.ContainsRune(`/\`, rune(rest[0])) || !strings.ContainsRune(`/\`, rune(rest[1])) {
		return true
	}
	host := rest[2:]
	if end := strings.IndexAny(host, `/\?#`); end >= 0 {
		host = host[:end]
	}
	if len(host) == 2 && isASCIILetter(host[0]) && (host[1] == ':' || host[1] == '|') {
		return true
	}
	return host == "" || hostOK(host, true)
}

func hostOK(host string, special bool) bool {
	if strings.HasPrefix(host, "[") {
		inner := strings.TrimSuffix(host[1:], "]")
		return strings.HasSuffix(host, "]") && strings.Contains(inner, ":") && strings.Trim(inner, "0123456789abcdefABCDEF:.") == ""
	}
	if !special {
		return !strings.ContainsAny(host, "\x00 #/:<>?@[\\]^|")
	}
	decoded, err := url.PathUnescape(host)
	if err != nil || !utf8.ValidString(decoded) || strings.ContainsAny(decoded, "\x00 #/:<>?@[\\]^|%\x7f") || strings.IndexFunc(decoded, func(r rune) bool { return r < ' ' }) >= 0 {
		return false
	}
	return !endsInNumber(decoded) || ipv4OK(decoded)
}

// endsInNumber says the last label of a host is a number, which the parser then
// reads as an IPv4 address and refuses if it is not one.
func endsInNumber(host string) bool {
	labels := strings.Split(host, ".")
	if last := labels[len(labels)-1]; last == "" && len(labels) > 1 {
		labels = labels[:len(labels)-1]
	}
	last := labels[len(labels)-1]
	if last == "" {
		return false
	}
	if _, ok := ipv4Number(last); ok {
		return true
	}
	return strings.Trim(last, "0123456789") == ""
}

// ipv4Number is a part of an IPv4 address: decimal, 0x hexadecimal, or 0 octal.
func ipv4Number(part string) (uint64, bool) {
	base := 10
	switch {
	case len(part) >= 2 && (part[:2] == "0x" || part[:2] == "0X"):
		part, base = part[2:], 16
	case len(part) >= 2 && part[0] == '0':
		part, base = part[1:], 8
	}
	if part == "" {
		return 0, base == 16
	}
	n, err := strconv.ParseUint(part, base, 64)
	return n, err == nil
}

func ipv4OK(host string) bool {
	parts := strings.Split(strings.TrimSuffix(host, "."), ".")
	if len(parts) > 4 {
		return false
	}
	var last uint64
	for i, part := range parts {
		n, ok := ipv4Number(part)
		if !ok || (i < len(parts)-1 && n > 255) {
			return false
		}
		last = n
	}
	limit := uint64(1) << (8 * (5 - len(parts)))
	return last < limit
}
