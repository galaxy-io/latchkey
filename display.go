package latchkey

import (
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

// The server's limits on display names and logos (display.go in
// datastore/internal/write). The SDK checks them at startup, so a product
// never starts with a push the server refuses every time.
const (
	maxDisplayName = 64   // characters
	maxLogoURL     = 2048 // bytes
)

// validDisplayName reports whether the server accepts name: empty, or at
// most maxDisplayName characters with no blank edges or invisible characters.
// Proto strings are valid UTF-8, so that check is the server's alone.
func validDisplayName(name string) bool {
	return name == "" || strings.TrimSpace(name) == name &&
		utf8.RuneCountInString(name) <= maxDisplayName &&
		!strings.ContainsFunc(name, invisible)
}

// invisible reports whether r is a control, format or line or paragraph
// separator character.
func invisible(r rune) bool {
	return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp)
}

// escapedURL reports whether s is printable ASCII with no quotes, angle
// brackets, backslash or backtick, as an escaped URL is.
func escapedURL(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool {
		return r <= ' ' || r > '~' || strings.ContainsRune("\"'<>\\`", r)
	})
}

// validLogoURL reports whether the server accepts logo: empty, or an
// escaped https URL with no credentials of at most maxLogoURL bytes.
func validLogoURL(logo string) bool {
	if logo == "" {
		return true
	}
	u, err := url.Parse(logo)
	return len(logo) <= maxLogoURL && escapedURL(logo) && err == nil &&
		u.Scheme == "https" && u.Host != "" && u.User == nil
}

// readDomain checks a file's (latchkey.v1.domain) option and keeps it. Every
// file that sets it must say the same thing, so the push cannot depend on the
// order the services were passed in.
func (c *compiler) readDomain(f protoreflect.FileDescriptor) {
	opts := f.Options()
	if opts == nil || !proto.HasExtension(opts, latchkeyv1.E_Domain) {
		return
	}
	at := f.Path()
	d, _ := proto.GetExtension(opts, latchkeyv1.E_Domain).(*latchkeyv1.Domain)
	switch {
	case unknown(d):
		c.fail(at, "the domain option has fields this SDK does not know, so upgrade the SDK")
		return
	case d.GetName() != c.domain:
		c.fail(at, "the domain option names %q, not %q", d.GetName(), c.domain)
		return
	}
	bad := false
	if !validDisplayName(d.GetDisplayName()) {
		c.fail(at, "domain display name %q has blank edges, invisible characters or more than %d characters", d.GetDisplayName(), maxDisplayName)
		bad = true
	}
	if !validLogoURL(d.GetLogoUrl()) {
		c.fail(at, "domain logo is not an escaped https URL of at most %d bytes", maxLogoURL)
		bad = true
	}
	switch {
	case bad:
	case c.display == nil:
		c.display, c.displayFrom = d, at
	case !proto.Equal(c.display, d):
		c.fail(at, "the domain option differs from the one in %s", c.displayFrom)
	}
}
