package write

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/galaxy-io/latchkey/datastore"
)

const (
	// maxDisplayName is the longest display name, in characters.
	maxDisplayName = 64
	// maxLogoURL is the longest https logo URL.
	maxLogoURL = 2048
	// maxLogoBytes is the largest image a data URI logo may carry.
	maxLogoBytes = 64 << 10
)

// logoDataRE matches the data URI logos the UI renders as an image: base64
// PNG, JPEG, WebP or SVG. An image element never runs an SVG's scripts.
var logoDataRE = regexp.MustCompile(`^data:image/(png|jpeg|webp|svg\+xml);base64,`)

// checkDisplayName refuses a name people could not read or that would
// mislead: blank edges, control characters, or more than maxDisplayName
// characters. Empty means none.
func checkDisplayName(what, name string) error {
	if name == "" {
		return nil
	}
	if !utf8.ValidString(name) || strings.TrimSpace(name) != name ||
		utf8.RuneCountInString(name) > maxDisplayName ||
		strings.ContainsFunc(name, unicode.IsControl) {
		return fmt.Errorf("%w: %s display name %q", datastore.ErrInvalid, what, name)
	}
	return nil
}

// checkLogoURL accepts an https URL with no credentials, or a base64 data
// URI of an image of at most maxLogoBytes. Empty means none.
func checkLogoURL(domain, logo string) error {
	if logo == "" {
		return nil
	}
	invalid := fmt.Errorf("%w: domain %q logo URL", datastore.ErrInvalid, domain)
	if prefix := logoDataRE.FindString(logo); prefix != "" {
		data, err := base64.StdEncoding.DecodeString(logo[len(prefix):])
		if err != nil || len(data) == 0 || len(data) > maxLogoBytes {
			return invalid
		}
		return nil
	}
	if len(logo) > maxLogoURL {
		return invalid
	}
	u, err := url.Parse(logo)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return invalid
	}
	return nil
}
