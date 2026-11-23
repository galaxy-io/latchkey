package write

import (
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/galaxy-io/latchkey/datastore"
)

const (
	// maxDisplayName is the longest display name, in characters.
	maxDisplayName = 64
	// maxLogoURL is the longest logo URL, in bytes. The schema has the same
	// limit.
	maxLogoURL = 2048
)

// checkDisplayName refuses a name people could not read or that would
// mislead: blank edges, control, format or line separator characters (such
// as a zero width space or a right to left override), or more than
// maxDisplayName characters. Empty means none.
func checkDisplayName(what, name string) error {
	if name == "" {
		return nil
	}
	if !utf8.ValidString(name) || strings.TrimSpace(name) != name ||
		utf8.RuneCountInString(name) > maxDisplayName ||
		strings.ContainsFunc(name, invisible) {
		return fmt.Errorf("%w: %s display name %q", datastore.ErrInvalid, what, name)
	}
	return nil
}

// invisible reports whether r is a control, format or line or paragraph
// separator character.
func invisible(r rune) bool {
	return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp)
}

// escapedURL reports whether s is printable ASCII with no quotes, angle
// brackets, backslash or backtick, as an escaped URL is. It is then safe as
// is in any HTML attribute.
func escapedURL(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool {
		return r <= ' ' || r > '~' || strings.ContainsRune("\"'<>\\`", r)
	})
}

// checkLogoURL accepts an escaped https URL with no credentials of at most
// maxLogoURL bytes. Empty means none.
func checkLogoURL(domain, logo string) error {
	if logo == "" {
		return nil
	}
	u, err := url.Parse(logo)
	if len(logo) > maxLogoURL || !escapedURL(logo) || err != nil ||
		u.Scheme != "https" || u.Host == "" || u.User != nil {
		return fmt.Errorf("%w: domain %q logo URL", datastore.ErrInvalid, domain)
	}
	return nil
}
