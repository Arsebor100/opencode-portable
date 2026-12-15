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

# Keep mode is decided up front (env/args are already known) so the exe can
# live in one stable folder across keep runs instead of a fresh GUID folder
# full of 283 MB copies. If the stable exe is busy (another run in progress),
# fall back to a GUID folder for this run (hybrid; the .keep marker below
# protects those too).
$earlyArgs = @()
if ($env:OPENCODE_PORTABLE_ARGS) { $earlyArgs = $env:OPENCODE_PORTABLE_ARGS -split '\s+' }
$keepEarly = ($env:OPENCODE_PORTABLE_KEEP -eq '1') -or ($earlyArgs -contains '--keep')
$stableDir = Join-Path $env:TEMP "OpenCodePortable-keep"
$useStable = $keepEarly
if ($useStable) {
    $stableExe = Join-Path $stableDir "OpenCodePortable.exe"
    if (Test-Path -LiteralPath $stableExe) {
        try {
            $probe = [IO.File]::Open($stableExe, [IO.FileMode]::Open, [IO.FileAccess]::ReadWrite, [IO.FileShare]::None)
            $probe.Close()
        } catch {
            $useStable = $false
        }
    }
}
if ($useStable) {
    $dir = $stableDir
} else {
    $dir = Join-Path $env:TEMP ("OpenCodePortable-" + [guid]::NewGuid().ToString("N"))
}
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

function Get-LatestTag([string]$repo) {
    # Resolve the latest tag via the API so the .sha256 can be fetched from
    # the immutable versioned URL. The latest/download redirector for the
    # .sha256 asset served a stale previous-release hash for minutes after
    # v0.3.3 was published (caught live by e2e: exe fresh, sha stale).
    try {
        $txt = (Invoke-WebRequest -Uri "https://api.github.com/repos/$repo/releases/latest" -UseBasicParsing -TimeoutSec 30 -Headers @{ "User-Agent" = "OpenCodePortable" }).Content
        if ($txt -is [byte[]]) { $txt = [Text.Encoding]::UTF8.GetString($txt) }
        $rel = [string]$txt | ConvertFrom-Json
        if ($rel.tag_name) { return [string]$rel.tag_name }
    } catch { }
    return ""
}

function Get-ExpectedSha256([string]$u, [string]$tag) {
    if ($tag) {
        $shaUrl = ($u -replace '/releases/latest/download/', "/releases/download/$tag/") + ".sha256"
    } else {
        $shaUrl = $u + ".sha256"
    }
    # Up to 3 attempts (2 retries, 2s apart): a transient network glitch on
    # this tiny file must not turn the fail-closed policy into a false refuse.
    # Policy itself stays fail-closed: no hash after all attempts -> "".
    for ($attempt = 1; $attempt -le 3; $attempt++) {
        try {
            $txt = (Invoke-WebRequest -Uri $shaUrl -UseBasicParsing -TimeoutSec 30).Content
            # PowerShell 5.1 returns Byte[] for octet-stream content; decode it.
            if ($txt -is [byte[]]) { $txt = [Text.Encoding]::UTF8.GetString($txt) }
            $m = [regex]::Match([string]$txt, '(?i)\b([a-f0-9]{64})\b')
            if ($m.Success) { return $m.Groups[1].Value.ToLowerInvariant() }
        } catch { }
        if ($attempt -lt 3) { Start-Sleep -Seconds 2 }
    }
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
    # Fetch size + checksum BEFORE downloading: fail fast without leaving a
    # half-download behind, and allow reusing a stable keep exe whose hash
    # already matches the release (no 283 MB re-download on repeat runs).
    $expected = Get-ExpectedSize $url
    $shaTag = $ver
    if (-not $shaTag) { $shaTag = Get-LatestTag $Repo }
    $expectedSha = Get-ExpectedSha256 $url $shaTag
    if (-not $expectedSha) {
        throw "Could not fetch the SHA256 checksum file. Refusing to run an unverified exe; run the command again."
    }
    $reuse = $false
    if ($useStable -and (Test-Path -LiteralPath $exe)) {
        $existingSha = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash.ToLowerInvariant()
        if ($existingSha -eq $expectedSha) {
            $reuse = $true
            Write-Host "Stable exe already matches SHA256 $expectedSha - reusing, no download." -ForegroundColor Green
        }
    }
    if (-not $reuse) {
        # A stale stable exe must not be resumed onto a new version (curl
        # -C - would append the new tail to the old file and SHA would then
        # refuse every run). Delete it first and FAIL LOUDLY if that fails
        # (e.g. antivirus/lock race) instead of silently continuing.
        if ($useStable -and (Test-Path -LiteralPath $exe)) {
            Remove-Item -LiteralPath $exe -Force
        }
        Write-Host "Downloading $url" -ForegroundColor Cyan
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
    }
    $actualSha = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($actualSha -ne $expectedSha) {
        Remove-Item -LiteralPath $exe -Force -ErrorAction SilentlyContinue
        throw "SHA256 mismatch: expected $expectedSha, got $actualSha. Run the command again."
    }
    Write-Host "SHA256 OK: $actualSha" -ForegroundColor DarkGray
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
        # exe folder (the user is told below that it is kept).
        Set-Content -LiteralPath (Join-Path $dir "opencode-portable.keep") -Value "keep: launcher exe intentionally kept by user; do not auto-delete" -ErrorAction SilentlyContinue
        if ($useStable) {
            Write-Host "Launcher exe reuses the stable folder: $stableDir" -ForegroundColor Green
        }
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
