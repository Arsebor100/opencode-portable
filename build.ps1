<#
.SYNOPSIS
    Builds a single-file OpenCodePortable.exe with the official OpenCode CLI
    embedded inside it.

.DESCRIPTION
    Downloads the official OpenCode Windows x64 release (or uses a local
    opencode.exe), embeds it into the Go launcher and writes the resulting
    280 MB executable to dist\OpenCodePortable.exe.

.EXAMPLE
    .\build.ps1
    .\build.ps1 -Version v2.5.0
    .\build.ps1 -OpenCodeExe C:\tools\opencode.exe
    .\build.ps1 -Baseline
#>
[CmdletBinding()]
param(
    [string]$Version = "",
    [string]$BuildVersion = "",
    [string]$OpenCodeExe = "",
    [string]$ZipPath = "",
    [string]$Output = "dist\OpenCodePortable.exe",
    [switch]$Baseline,
    [switch]$KeepPayload
)

$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"

$root = $PSScriptRoot
if (-not $root) { $root = (Get-Location).Path }
$launcherDir = Join-Path $root "launcher"
$payloadPath = Join-Path $launcherDir "payload\opencode.exe"
$work = Join-Path $env:TEMP ("opencode-portable-build-" + [guid]::NewGuid().ToString("N"))
$outAbs = if ([System.IO.Path]::IsPathRooted($Output)) { $Output } else { Join-Path $root $Output }

function Write-Step([string]$text) {
    Write-Host ""
    Write-Host "==> $text" -ForegroundColor Cyan
}

function Get-LocalVersion {
    try {
        $exact = & git describe --tags --exact-match 2>$null
        if ($LASTEXITCODE -eq 0 -and $exact) { return $exact.Trim() }
        $v = & git describe --tags --always 2>$null
        if ($LASTEXITCODE -eq 0 -and $v) {
            $v = $v.Trim()
            # Bare short SHA (shallow CI checkout): not a version. Returning
            # it would poison self-update comparisons; "dev" skips the check.
            if ($v -match '^[0-9a-f]{7,40}$') { return "dev" }
            return $v
        }
    } catch { }
    return "dev"
}

function Get-Commit {
    try {
        $c = & git rev-parse --short HEAD 2>$null
        if ($LASTEXITCODE -eq 0 -and $c) { return $c.Trim() }
    } catch { }
    return ""
}

if (-not (Test-Path $payloadPath)) {
    throw "Payload placeholder not found: $payloadPath"
}

$placeholder = [System.IO.File]::ReadAllBytes($payloadPath)
New-Item -ItemType Directory -Force -Path $work | Out-Null
New-Item -ItemType Directory -Force -Path (Split-Path -Parent $outAbs) | Out-Null

try {
    $sourceExe = ""
    if ($OpenCodeExe) {
        if (-not (Test-Path $OpenCodeExe)) { throw "opencode.exe not found: $OpenCodeExe" }
        $sourceExe = (Resolve-Path $OpenCodeExe).Path
        Write-Step "Using local OpenCode binary: $sourceExe"
    }
    else {
        $zip = $ZipPath
        if (-not $zip) {
            $asset = if ($Baseline) { "opencode-windows-x64-baseline.zip" } else { "opencode-windows-x64.zip" }
            if (-not $Version -or $Version -eq "latest") {
                $url = "https://github.com/sst/opencode/releases/latest/download/$asset"
            }
            else {
                $url = "https://github.com/sst/opencode/releases/download/$Version/$asset"
            }
            $zip = Join-Path $work $asset
            Write-Step "Downloading $url"
            if (Get-Command curl.exe -ErrorAction SilentlyContinue) {
                & curl.exe -L --fail --retry 3 --progress-bar -o $zip $url
                if ($LASTEXITCODE -ne 0) { throw "curl failed with exit code $LASTEXITCODE" }
            }
            else {
                Invoke-WebRequest -Uri $url -OutFile $zip -UseBasicParsing
            }
        }

        Write-Step "Extracting $zip"
        $extract = Join-Path $work "unzipped"
        Expand-Archive -LiteralPath $zip -DestinationPath $extract -Force
        $exe = Get-ChildItem -Path $extract -Recurse -File -Filter "opencode.exe" |
            Sort-Object Length -Descending |
            Select-Object -First 1
        if (-not $exe -or $exe.Length -lt 50MB) {
            throw "opencode.exe was not found in the archive (or is unexpectedly small)."
        }
        $sourceExe = $exe.FullName
    }

    $sourceSize = (Get-Item $sourceExe).Length
    if ($sourceSize -lt 50MB) {
        throw "$sourceExe looks too small ($sourceSize bytes) to be the real OpenCode binary."
    }
    Write-Step "Embedding OpenCode ($([math]::Round($sourceSize / 1MB, 1)) MB)"
    Copy-Item -LiteralPath $sourceExe -Destination $payloadPath -Force

        $resolvedBuildVersion = $BuildVersion
    if (-not $resolvedBuildVersion) { $resolvedBuildVersion = Get-LocalVersion }
    $commit = Get-Commit
    $ldflags = "-s -w -X main.buildVersion=$resolvedBuildVersion"
    if ($commit) { $ldflags += " -X main.buildCommit=$commit" }

    Write-Step "Building launcher (version $resolvedBuildVersion, upstream OpenCode $Version)" 
    Push-Location $launcherDir
    try {
        & go build -trimpath -ldflags $ldflags -o $outAbs .
        if ($LASTEXITCODE -ne 0) { throw "go build failed with exit code $LASTEXITCODE" }
    }
    finally {
        Pop-Location
    }

    $hash = (Get-FileHash -LiteralPath $outAbs -Algorithm SHA256).Hash.ToLowerInvariant()
    "$hash  OpenCodePortable.exe" | Set-Content -LiteralPath "$outAbs.sha256" -Encoding ascii
    $outSize = (Get-Item $outAbs).Length

    Write-Host ""
    Write-Host "Built: $outAbs" -ForegroundColor Green
    Write-Host "Size:  $([math]::Round($outSize / 1MB, 1)) MB"
    Write-Host "SHA256: $hash"
    Write-Host ""
}
finally {
    if (-not $KeepPayload) {
        # Never leave the 275 MB real binary in the repo. The exe already
        # contains a copy; the placeholder keeps //go:embed valid for clones.
        [System.IO.File]::WriteAllBytes($payloadPath, $placeholder)
    }
    Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
