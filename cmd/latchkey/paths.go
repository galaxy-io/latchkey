package main

import (
	"fmt"
	"os"
	"path/filepath"
)

// defaultContextPath is where contexts live, beside Filament's in the user's
// config directory.
func defaultContextPath() (string, error) {
	if root := os.Getenv("XDG_CONFIG_HOME"); root != "" {
		return filepath.Join(root, "latchkey", "contexts.yaml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".config", "latchkey", "contexts.yaml"), nil
}

func (a *cliApp) credentialsPath() string {
	return filepath.Join(filepath.Dir(a.contextPath), "credentials.yaml")
}
