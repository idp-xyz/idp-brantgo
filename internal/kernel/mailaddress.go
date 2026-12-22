package kernel

import (
	netmail "net/mail"
	"strings"
)

// ValidMailAddress reports whether s is a mail address a message can be sent to: one plain
// local@domain address in ASCII, at most 254 characters, without a name, comments or quoting.
func ValidMailAddress(s string) bool {
	if len(s) > 254 || strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r >= 0x7f }) {
		return false
	}
	a, err := netmail.ParseAddress(s)
	domain := s[strings.LastIndexByte(s, '@')+1:]
	return err == nil && a.Name == "" && a.Address == s && strings.Contains(domain, ".") && !strings.HasPrefix(domain, "[")
}
