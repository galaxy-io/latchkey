package latchkey

import (
	"errors"
	"fmt"
	"net/url"
)

// Mode is how a product enforces Latchkey's decisions.
type Mode int

const (
	// ModeOff checks nothing. The product behaves as it does without Latchkey.
	ModeOff Mode = iota + 1
	// ModeShadow checks every request against the service, logs each
	// decision and allows everything, to measure a rollout first.
	ModeShadow
	// ModeRemote enforces the service's decisions.
	ModeRemote
)

func (m Mode) String() string {
	switch m {
	case ModeOff:
		return "off"
	case ModeShadow:
		return "shadow"
	case ModeRemote:
		return "remote"
	}
	return fmt.Sprintf("Mode(%d)", int(m))
}

// Config is LATCHKEY_MODE and LATCHKEY_ADDR, read once at startup.
type Config struct {
	Mode Mode
	// Addr is the Latchkey service's address. Set in shadow and remote mode.
	Addr string
}

// ConfigFromEnv reads LATCHKEY_MODE and LATCHKEY_ADDR. It refuses an
// unknown mode, shadow or remote with no address, any mode but off without
// an identity provider, and an unset mode while one is configured, so a typo
// or a missing variable never turns enforcement off. embedded is refused
// until it ships.
func ConfigFromEnv(getenv func(string) string, identityConfigured bool) (Config, error) {
	raw, addr := getenv("LATCHKEY_MODE"), getenv("LATCHKEY_ADDR")
	var mode Mode
	switch raw {
	case "":
		if identityConfigured {
			return Config{}, errors.New("LATCHKEY_MODE: must be set while an identity provider is configured: off, shadow or remote")
		}
		return Config{Mode: ModeOff}, nil
	case "off":
		return Config{Mode: ModeOff}, nil
	case "shadow":
		mode = ModeShadow
	case "remote":
		mode = ModeRemote
	case "embedded":
		return Config{}, errors.New("LATCHKEY_MODE: embedded is not available yet")
	default:
		return Config{}, fmt.Errorf("LATCHKEY_MODE: %q is not off, shadow or remote", raw)
	}
	if !identityConfigured {
		return Config{}, fmt.Errorf("LATCHKEY_MODE: %s needs an identity provider, since there is no caller to check", mode)
	}
	if addr == "" {
		return Config{}, fmt.Errorf("LATCHKEY_ADDR: must be set in %s mode", mode)
	}
	if u, err := url.Parse(addr); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Config{}, fmt.Errorf("LATCHKEY_ADDR: %q is not an http or https URL", addr)
	}
	return Config{Mode: mode, Addr: addr}, nil
}
