// Package authority reads who holds instance-level rights from the
// environment. LATCHKEY_DOMAINS maps each domain to its owner, as
// comma-separated domain=type:id pairs such as
// filament=service:filament,alchemy=service:alchemy. LATCHKEY_OPERATORS
// lists the operators, as comma-separated type:id.
package authority

import (
	"fmt"
	"os"
	"strings"

	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/server"
)

// FromEnv reads the authority. Both variables may be empty: with no owners
// nothing can register kinds, and with no operators nothing can retire them.
func FromEnv() (server.Authority, error) {
	a := server.Authority{Owners: map[string]engine.Subject{}}
	for _, pair := range list(os.Getenv("LATCHKEY_DOMAINS")) {
		domain, owner, ok := strings.Cut(pair, "=")
		if !ok {
			return server.Authority{}, fmt.Errorf("LATCHKEY_DOMAINS: %q is not domain=type:id", pair)
		}
		subject, err := engine.ParseSubject(owner)
		if err != nil {
			return server.Authority{}, fmt.Errorf("LATCHKEY_DOMAINS: %s: %w", domain, err)
		}
		if _, twice := a.Owners[domain]; twice {
			return server.Authority{}, fmt.Errorf("LATCHKEY_DOMAINS: %s is listed twice", domain)
		}
		a.Owners[domain] = subject
	}
	for _, operator := range list(os.Getenv("LATCHKEY_OPERATORS")) {
		subject, err := engine.ParseSubject(operator)
		if err != nil {
			return server.Authority{}, fmt.Errorf("LATCHKEY_OPERATORS: %w", err)
		}
		a.Operators = append(a.Operators, subject)
	}
	return a, nil
}

// list splits a comma-separated value and drops the space around each entry.
func list(value string) []string {
	var entries []string
	for entry := range strings.SplitSeq(value, ",") {
		if entry = strings.TrimSpace(entry); entry != "" {
			entries = append(entries, entry)
		}
	}
	return entries
}
