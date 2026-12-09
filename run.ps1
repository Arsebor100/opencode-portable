# OpenCode Portable - one-command launcher.
#
# Usage (PowerShell):
#   irm https://raw.githubusercontent.com/Arsebor100/opencode-portable/main/run.ps1 | iex
#
# Downloads the latest OpenCodePortable.exe from GitHub Releases into a
# temporary folder and runs it right here, in this same console window.
# When you exit OpenCode, the temporary folder is deleted; nothing is left
# on this PC except chats you chose to save to the Desktop.
#
# Environment variables (optional):
#   OPENCODE_PORTABLE_REPO     override "owner/repo"
#   OPENCODE_PORTABLE_VERSION  pin a release tag, e.g. v0.2.0
#   OPENCODE_PORTABLE_ARGS     extra launcher arguments, e.g. "--gui"

$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"

$Repo = "Arsebor100/opencode-portable"
if ($env:OPENCODE_PORTABLE_REPO) { $Repo = $env:OPENCODE_PORTABLE_REPO }

if ($Repo -like "YOUR_*") {
    Write-Host "Set your GitHub repository in run.ps1 first." -ForegroundColor Yellow
    return
}

$ver = $env:OPENCODE_PORTABLE_VERSION
if ($ver) {
    $url = "https://github.com/$Repo/releases/download/$ver/OpenCodePortable.exe"
} else {
    $url = "https://github.com/$Repo/releases/latest/download/OpenCodePortable.exe"
}

$dir = Join-Path $env:TEMP ("OpenCodePortable-" + [guid]::NewGuid().ToString("N"))
$exe = Join-Path $dir "OpenCodePortable.exe"
$code = 0

New-Item -ItemType Directory -Force -Path $dir | Out-Null
try {
    Write-Host "Downloading $url" -ForegroundColor Cyan
    if (Get-Command curl.exe -ErrorAction SilentlyContinue) {
        & curl.exe -L --fail --retry 3 --progress-bar -o $exe $url
        if ($LASTEXITCODE -ne 0) { throw "curl failed with exit code $LASTEXITCODE" }
    } else {
        Invoke-WebRequest -Uri $url -OutFile $exe -UseBasicParsing
    }
    Unblock-File -LiteralPath $exe -ErrorAction SilentlyContinue

    $launcherArgs = @("--temp")
    if ($env:OPENCODE_PORTABLE_ARGS) {
        $launcherArgs += $env:OPENCODE_PORTABLE_ARGS -split '\s+'
    }

    # Same window: the launcher inherits this console (menu, TUI and the
    # "press Enter" GUI wait all happen right here).
    & $exe @launcherArgs
    $code = $LASTEXITCODE
}
catch {
    Write-Host ""
    Write-Host "Failed: $_" -ForegroundColor Red
    $code = 1
}
finally {
    Start-Sleep -Milliseconds 500
    Remove-Item -LiteralPath $dir -Recurse -Force -ErrorAction SilentlyContinue
}

# No "exit" here on purpose: when pasted via irm|iex this script runs inside
# your shell, and exiting would close your window. The shell just continues.
