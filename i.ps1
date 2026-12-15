# Short installer alias for OpenCode Portable.
# Canonical: irm https://raw.githubusercontent.com/Arsebor100/opencode-portable/main/run.ps1 | iex
# Even shorter: irm is.gd/ocars | iex
# NOTE: is.gd is a third-party redirect service; its target can be changed
# without touching GitHub. Prefer the canonical full URL above.
$__savedEA = $ErrorActionPreference
try {
    $ErrorActionPreference = "Stop"
    irm https://raw.githubusercontent.com/Arsebor100/opencode-portable/main/run.ps1 | iex
}
finally {
    $ErrorActionPreference = $__savedEA
    Remove-Variable __savedEA -ErrorAction SilentlyContinue
}
