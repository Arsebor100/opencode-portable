# OpenCode Portable - one-command launcher.
#
# Usage (PowerShell):
#   irm https://raw.githubusercontent.com/Arsebor100/opencode-portable/main/run.ps1 | iex
# Short alias (third-party redirect is.gd, use at your own risk): irm is.gd/ocars | iex
#
# Downloads the latest OpenCodePortable.exe from GitHub Releases into a
# temporary folder and runs it right here, in this same console window.
# When you exit OpenCode, the temporary folder is deleted; nothing is left
# on this PC except chats you chose to save to the Desktop.
#
# Environment variables (optional):
#   OPENCODE_PORTABLE_KEEP       set to 1 to KEEP everything after exit
#                                (stable folder %TEMP%\opencode-portable-keep,
#                                re-running the command continues there)
#   OPENCODE_PORTABLE_REPO     override "owner/repo"
#   OPENCODE_PORTABLE_VERSION  pin a release tag, e.g. v0.2.0
#   OPENCODE_PORTABLE_ARGS     extra launcher arguments, e.g. "--gui"

$__savedEAP = $ErrorActionPreference
$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

$Repo = "Arsebor100/opencode-portable"
if ($env:OPENCODE_PORTABLE_REPO) { $Repo = $env:OPENCODE_PORTABLE_REPO }

if ($Repo -like "YOUR_*") {
    Write-Host "Set your GitHub repository in run.ps1 first." -ForegroundColor Yellow
    $ErrorActionPreference = $__savedEAP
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

function Get-ExpectedSha256([string]$u) {
    $shaUrl = $u + ".sha256"
    try {
        $txt = (Invoke-WebRequest -Uri $shaUrl -UseBasicParsing -TimeoutSec 30).Content
        # PowerShell 5.1 returns Byte[] for octet-stream content; decode it.
        if ($txt -is [byte[]]) { $txt = [Text.Encoding]::UTF8.GetString($txt) }
        $m = [regex]::Match([string]$txt, '(?i)\b([a-f0-9]{64})\b')
        if ($m.Success) { return $m.Groups[1].Value.ToLowerInvariant() }
    } catch { }
    return ""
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
    $expectedSha = Get-ExpectedSha256 $url
    if ($expectedSha) {
        $actualSha = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash.ToLowerInvariant()
        if ($actualSha -ne $expectedSha) {
            Remove-Item -LiteralPath $exe -Force -ErrorAction SilentlyContinue
            throw "SHA256 mismatch: expected $expectedSha, got $actualSha. Run the command again."
        }
        Write-Host "SHA256 OK: $actualSha" -ForegroundColor DarkGray
    } else {
        Remove-Item -LiteralPath $exe -Force -ErrorAction SilentlyContinue
        throw "Could not fetch the SHA256 checksum file. Refusing to run an unverified exe; run the command again."
    }
    Unblock-File -LiteralPath $exe -ErrorAction SilentlyContinue

    $launcherArgs = @("--temp")
    if ($env:OPENCODE_PORTABLE_ARGS) {
        $launcherArgs += $env:OPENCODE_PORTABLE_ARGS -split '\s+'
    }

    # KEEP mode: leave the data behind instead of deleting it on exit.
    # Data goes to a stable folder so the same command later continues
    # exactly where you stopped (sessions, config, chats all preserved).
    $keep = ($env:OPENCODE_PORTABLE_KEEP -eq '1') -or ($launcherArgs -contains '--keep')
    $installHome = $launcherArgs -contains '--install-home'
    if ($keep) {
        if ($launcherArgs -notcontains '--keep') { $launcherArgs += '--keep' }
        if (-not $env:OPENCODE_PORTABLE_ROOT) {
            $env:OPENCODE_PORTABLE_ROOT = Join-Path $env:TEMP 'opencode-portable-keep'
        }
        Write-Host "KEEP mode: data will stay in $env:OPENCODE_PORTABLE_ROOT" -ForegroundColor Green
        Write-Host "Re-run this same command any time to continue there." -ForegroundColor Green
        # Marker so the launcher's stale-temp cleanup never deletes this
        # GUID exe folder (the user is told below that it is kept).
        Set-Content -LiteralPath (Join-Path $dir "opencode-portable.keep") -Value "keep: launcher exe intentionally kept by user; do not auto-delete" -ErrorAction SilentlyContinue
        if ($installHome) {
            Write-Host "After exit it will also install/update opencode-ars in C:\Arsebor100\opencode-ars" -ForegroundColor Green
        }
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
    if ($keep) {
        Write-Host ""
        Write-Host "Kept (not deleted):" -ForegroundColor Green
        Write-Host "  launcher exe: $exe"
        if (Test-Path $env:OPENCODE_PORTABLE_ROOT) {
            Write-Host "  data folder:  $env:OPENCODE_PORTABLE_ROOT"
            Write-Host "Delete those two paths any time to remove everything."
        } else {
            Write-Host "  data folder:  (moved by launcher, e.g. to C:\Arsebor100\opencode-ars)"
        }
    } else {
        # Antivirus may hold the fresh exe for a few seconds; retry the delete
        # a few times so no 280 MB temp copies are left behind.
        for ($i = 0; $i -lt 6 -and (Test-Path $dir); $i++) {
            Remove-Item -LiteralPath $dir -Recurse -Force -ErrorAction SilentlyContinue
            Start-Sleep -Milliseconds 700
        }
    }
    $ErrorActionPreference = $__savedEAP
}

# No "exit" here on purpose: when pasted via irm|iex this script runs inside
# your shell, and exiting would close your window. The shell just continues.
