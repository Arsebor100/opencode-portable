package main

import _ "embed"

// The build script replaces launcher/payload/opencode.exe with the real
// OpenCode CLI binary. During development a tiny placeholder is enough:
// the launcher prefers an opencode.exe sitting next to itself.
//
//go:embed payload/opencode.exe
var embeddedOpenCode []byte
