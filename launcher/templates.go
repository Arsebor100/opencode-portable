package main

import _ "embed"

// Factory settings for every fresh portable OpenCode. These files are
// byte-exact copies of the owner's home ARS install
// (C:\Arsebor100\opencode-ars\config\opencode), so a new portable copy on
// any PC starts with exactly the same settings: Big Pickle model config,
// portable AGENTS rules and TUI cli settings. To change the defaults,
// edit the owner's ARS install, re-copy its config files here, rebuild.
//
//go:embed templates/opencode.json
var templateConfigJSON []byte

//go:embed templates/AGENTS.md
var templateAgentsMD []byte

//go:embed templates/cli.json
var templateCliJSON []byte
