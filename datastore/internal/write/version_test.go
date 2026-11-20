package write

import (
	"strings"
	"testing"

	"github.com/galaxy-io/latchkey"
)

// sdkRefuses registers with no services, so the SDK always refuses, and
// reports whether its error names any of the given problems.
func sdkRefuses(domain, version string, problems ...string) bool {
	_, err := latchkey.NewRegistration(domain, version, nil)
	return err != nil && containsAny(err.Error(), problems)
}

func containsAny(s string, subs []string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// The SDK refuses at startup exactly the versions the server would refuse on
// every push, so a product never starts with a version that can never
// register.
func TestSDKVersionsMatchTheServer(t *testing.T) {
	for _, v := range []string{
		"1.4.2", "v1.4.2", "1.4.2-rc.1", "v1.4.2+build.5", "v1", "1.2", "0.0.0",
		"", "latest", "1.4.2.1", "vv1.2.3", " 1.2.3", "1.4.2 ", "01.2.3", "V1.2.3", "v", "1.2.3-",
	} {
		_, serverErr := canonicalVersion(v)
		sdk := sdkRefuses("filament", v, "the version is empty", "is not semver")
		if sdk != (serverErr != nil) {
			t.Errorf("version %q: the SDK refuses it: %v, the server: %v", v, sdk, serverErr)
		}
	}
}

// The SDK refuses exactly the domain names the server refuses.
func TestSDKDomainNamesMatchTheServer(t *testing.T) {
	for _, d := range []string{
		"filament", "a", "a1_b", "alchemy",
		"", "latchkey", "Filament", "1abc", "_a", "a-b", "a.b", "émile", " a",
	} {
		serverErr := checkDomainName(d)
		sdk := sdkRefuses(d, "1.0.0", "the domain is empty", "is not a lowercase name, or is reserved")
		if sdk != (serverErr != nil) {
			t.Errorf("domain %q: the SDK refuses it: %v, the server: %v", d, sdk, serverErr)
		}
	}
}
