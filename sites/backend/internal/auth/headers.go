// Package auth tells the Go service who is calling. The Next server forwards the
// Auth.js session token and Go reads the session row it names. Auth.js runs
// sign-in, and writes the session rows through rpc/authjs (AuthService, internal
// only); this package only reads them.
package auth

// The headers the Next server sets on every call to Go. It drops any header with
// the x-query- prefix that a browser sent. packages/contract/src/headers.ts has
// the same names, and TestHeaderNamesMatchTheContract fails when they differ.
const (
	// SessionHeader carries the Auth.js session token.
	SessionHeader = "x-query-session"
	// JudgeGuestHeader carries the judging guest cookie's value.
	JudgeGuestHeader = "x-query-judge-guest"
	// ClientIPHeader carries the caller's address, resolved by the Next server.
	ClientIPHeader = "x-query-client-ip"
)
