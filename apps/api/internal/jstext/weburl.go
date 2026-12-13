package jstext

// IsWebURL reports whether s parses as a URL with the http or https scheme.
// new URL() and z.string().url() accept javascript:, data:, mailto: and file:, which
// become a clickable link in an email or on a page, so anything that ends up as a
// link allows these two only.
func IsWebURL(s string) bool {
	protocol, ok := URLProtocol(s)
	return ok && (protocol == "http:" || protocol == "https:")
}
