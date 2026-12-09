package db

import (
	"fmt"
	"strings"
)

// Normalize rewrites the user and password of a postgres:// or postgresql:// URL percent-encoded, reading them as
// libpq does (the Python services connect with the same value): they end at the "@" before the first "/", and "#",
// "?", "'" or "$" in them are ordinary characters. Everything else of the address, and a keyword/value address, is left
// as written. Normalizing twice changes nothing.
func Normalize(address string) string {
	scheme, rest, found := strings.Cut(address, "://")
	if !found || (scheme != "postgresql" && scheme != "postgres") {
		return address
	}
	authority, _, _ := strings.Cut(rest, "/")
	end := strings.LastIndexByte(authority, '@')
	if end < 0 {
		return address
	}
	user, password, given := strings.Cut(rest[:end], ":")
	userinfo := encodeUserinfo(user)
	if given {
		userinfo += ":" + encodeUserinfo(password)
	}
	return scheme + "://" + userinfo + rest[end:]
}

// encodeUserinfo decodes what is percent-encoded already and encodes every byte that is not unreserved (RFC 3986).
func encodeUserinfo(text string) string {
	hex := func(c byte) (byte, bool) {
		switch {
		case c >= '0' && c <= '9':
			return c - '0', true
		case c >= 'a' && c <= 'f':
			return c - 'a' + 10, true
		case c >= 'A' && c <= 'F':
			return c - 'A' + 10, true
		}
		return 0, false
	}
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c == '%' && i+2 < len(text) {
			high, first := hex(text[i+1])
			low, second := hex(text[i+2])
			if first && second {
				c, i = high<<4|low, i+2
			}
		}
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~", c) >= 0 {
			out.WriteByte(c)
		} else {
			fmt.Fprintf(&out, "%%%02X", c)
		}
	}
	return out.String()
}
