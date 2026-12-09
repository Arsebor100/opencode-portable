package main

import (
	"os"
	"path/filepath"
)

// ensureConfig seeds a fresh portable config from the embedded ARS factory
// templates (see templates.go): opencode.json, AGENTS.md rules and cli.json
// TUI settings. Existing files are never overwritten, so settings changed
// inside a portable install stay changed for that install.
func ensureConfig(configDir string) error {
	if err := ensureDir(configDir); err != nil {
		return err
	}
	jsonPath := filepath.Join(configDir, "opencode.json")
	jsoncPath := filepath.Join(configDir, "opencode.jsonc")
	if !exists(jsonPath) && !exists(jsoncPath) {
		if err := os.WriteFile(jsonPath, templateConfigJSON, 0o644); err != nil {
			return err
		}
	}
	if p := filepath.Join(configDir, "AGENTS.md"); !exists(p) {
		_ = os.WriteFile(p, templateAgentsMD, 0o644)
	}
	if p := filepath.Join(configDir, "cli.json"); !exists(p) {
		_ = os.WriteFile(p, templateCliJSON, 0o644)
	}
	return nil
}
