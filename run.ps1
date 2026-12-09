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
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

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

function Get-ExpectedSize([string]$u) {
    try {
        $resp = Invoke-WebRequest -Uri $u -Method Head -MaximumRedirection 5 -UseBasicParsing -TimeoutSec 30
        return [int64]$resp.Headers["Content-Length"]
    } catch {
        return 0
    }
}

function Save-WithResume([string]$u, [string]$out, [int64]$expected) {
    # Some networks/proxies cut long transfers (curl exit 18 after a few MB).
    # Resume (-C -) continues an interrupted download instead of starting
    # over, so each attempt makes more progress until the file is complete.
    for ($i = 1; $i -le 12; $i++) {
        & curl.exe -L --fail --http1.1 -C - --retry 3 --retry-all-errors --retry-delay 2 --progress-bar -o $out $u
        $exit = $LASTEXITCODE
        if ($exit -eq 0) { return $true }
        if ($expected -gt 0 -and (Test-Path $out) -and (Get-Item $out).Length -eq $expected) { return $true }
        if ($i -lt 12) {
            Write-Host ""
            Write-Host "Download interrupted, resuming (attempt $i of 12)..." -ForegroundColor Yellow
            Start-Sleep -Seconds 1
        }
    }
    return $false
}

New-Item -ItemType Directory -Force -Path $dir | Out-Null
try {
    Write-Host "Downloading $url" -ForegroundColor Cyan
    $expected = Get-ExpectedSize $url
    $ok = $false
    if (Get-Command curl.exe -ErrorAction SilentlyContinue) {
        $ok = Save-WithResume $url $exe $expected
    }
    if (-not $ok) {
        Write-Host "Trying the built-in downloader instead..." -ForegroundColor Yellow
        Remove-Item -LiteralPath $exe -Force -ErrorAction SilentlyContinue
        Invoke-WebRequest -Uri $url -OutFile $exe -UseBasicParsing -TimeoutSec 1800
    }
    if ($expected -gt 0) {
        $actual = (Get-Item $exe).Length
        if ($actual -ne $expected) {
            throw "Download incomplete: got $actual of $expected bytes. Run the command again."
        }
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
    # Antivirus may hold the fresh exe for a few seconds; retry the delete
    # a few times so no 280 MB temp copies are left behind.
    for ($i = 0; $i -lt 6 -and (Test-Path $dir); $i++) {
        Remove-Item -LiteralPath $dir -Recurse -Force -ErrorAction SilentlyContinue
        Start-Sleep -Milliseconds 700
    }
}

# No "exit" here on purpose: when pasted via irm|iex this script runs inside
# your shell, and exiting would close your window. The shell just continues.
