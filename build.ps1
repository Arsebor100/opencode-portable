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
            # Pin a concrete upstream tag: releases/latest is not a stable
            # target for v2.x, and a verified build needs an exact version
            # to check against the official SHA256SUMS manifest.
            if (-not $Version -or $Version -eq "latest") {
                $Version = "v2.5.0"
                Write-Step "Pinning upstream OpenCode $Version (pass -Version to change)"
            }
            $url = "https://github.com/sst/opencode/releases/download/$Version/$asset"
            $zip = Join-Path $work $asset
            Write-Step "Downloading $url"
            if (Get-Command curl.exe -ErrorAction SilentlyContinue) {
                & curl.exe -L --fail --retry 3 --progress-bar -o $zip $url
                if ($LASTEXITCODE -ne 0) { throw "curl failed with exit code $LASTEXITCODE" }
            }
            else {
                Invoke-WebRequest -Uri $url -OutFile $zip -UseBasicParsing
            }

            # Verify the downloaded archive against the official SHA256SUMS
            # from the same release BEFORE unpacking/embedding anything.
            $sumsUrl = "https://github.com/sst/opencode/releases/download/$Version/SHA256SUMS"
            Write-Step "Verifying $asset against official SHA256SUMS"
            $sumsTxt = (Invoke-WebRequest -Uri $sumsUrl -UseBasicParsing -TimeoutSec 60).Content
            if ($sumsTxt -is [byte[]]) { $sumsTxt = [Text.Encoding]::UTF8.GetString($sumsTxt) }
            $expectedHash = ""
            foreach ($line in ([string]$sumsTxt -split "`n")) {
                $parts = ($line.Trim() -split '\s+')
                if ($parts.Count -ge 2 -and $parts[1].TrimStart('*') -eq $asset) { $expectedHash = $parts[0].ToLowerInvariant(); break }
            }
            if (-not $expectedHash) { throw "SHA256SUMS ($Version) has no entry for $asset" }
            $actualHash = (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash.ToLowerInvariant()
            if ($actualHash -ne $expectedHash) {
                throw "SHA256 mismatch for $asset`: expected $expectedHash, got $actualHash"
            }
            Write-Host "SHA256 OK: $actualHash"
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

    # --- Windows branding: icon + manifest + VERSIONINFO into a .syso ---
    $sysoPath = Join-Path $launcherDir "versioninfo.syso"
    $brandingBin = ""
    $brandingItem = Get-Command goversioninfo -ErrorAction SilentlyContinue
    if ($brandingItem) { $brandingBin = $brandingItem.Source }
    elseif (Test-Path (Join-Path $env:USERPROFILE "go\bin\goversioninfo.exe")) { $brandingBin = Join-Path $env:USERPROFILE "go\bin\goversioninfo.exe" }
    if ($brandingBin) {
        $numVer = "0.0.0.0"
        if ($resolvedBuildVersion -match '^v?(\d+)\.(\d+)\.(\d+)') { $numVer = "$($Matches[1]).$($Matches[2]).$($Matches[3]).0" }
        Write-Step "Embedding icon + version info ($numVer)"
        $verParts = $numVer -split '\.'
        $fv = [ordered]@{ Major = [int]$verParts[0]; Minor = [int]$verParts[1]; Patch = [int]$verParts[2]; Build = [int]$verParts[3] }
        $vi = [ordered]@{
            FixedFileInfo  = [ordered]@{ FileVersion = $fv; ProductVersion = $fv; FileFlagsMask = "3f"; FileFlags = "00"; FileOS = "040004"; FileType = "01"; FileSubType = "00" }
            StringFileInfo = [ordered]@{ Comments = ""; CompanyName = "Arsebor100"; FileDescription = "OpenCode Portable"; FileVersion = $numVer; InternalName = "OpenCodePortable"; LegalCopyright = "Copyright (c) Arsebor100"; LegalTrademarks = ""; OriginalFilename = "OpenCodePortable.exe"; PrivateBuild = ""; ProductName = "OpenCode Portable"; ProductVersion = $resolvedBuildVersion; SpecialBuild = "" }
            VarFileInfo    = [ordered]@{ Translation = [ordered]@{ LangID = "0409"; CharsetID = "04B0" } }
        }
        $viJson = Join-Path $work "versioninfo.json"
        [System.IO.File]::WriteAllText($viJson, ($vi | ConvertTo-Json -Depth 5), [System.Text.UTF8Encoding]::new($false))
        & $brandingBin -64 -icon (Join-Path $launcherDir "icon.ico") -manifest (Join-Path $launcherDir "app.manifest") -o $sysoPath $viJson
        if ($LASTEXITCODE -ne 0) { throw "goversioninfo failed with exit code $LASTEXITCODE" }
    } else {
        Write-Warning "goversioninfo not found; building WITHOUT icon/version info (install: go install github.com/josephspurrier/goversioninfo/cmd/goversioninfo@v1.7.0)"
    }

    Write-Step "Building launcher (version $resolvedBuildVersion, upstream OpenCode $Version)" 
    Push-Location $launcherDir
    try {
        & go build -trimpath -buildvcs=false -ldflags $ldflags -o $outAbs .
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
    Remove-Item -LiteralPath (Join-Path $launcherDir "versioninfo.syso") -Force -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
