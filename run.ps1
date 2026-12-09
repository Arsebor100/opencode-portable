# OpenCode Portable - one-command launcher.
#
# Usage (PowerShell):
#   irm https://raw.githubusercontent.com/Arsebor100/opencode-portable/main/run.ps1 | iex
#
# Downloads the latest OpenCodePortable.exe from GitHub Releases into a
# temporary folder, runs it in no-trace mode and deletes the temporary folder
# afterwards. Chats can still be saved to the Desktop from inside the app.
#
# Environment variables (optional):
#   OPENCODE_PORTABLE_REPO     override "owner/repo"
#   OPENCODE_PORTABLE_VERSION  pin a release tag, e.g. v1.0.0
#   OPENCODE_PORTABLE_ARGS     extra launcher arguments, e.g. "--work D:\proj"

$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"

$Repo = "Arsebor100/opencode-portable"
if ($env:OPENCODE_PORTABLE_REPO) { $Repo = $env:OPENCODE_PORTABLE_REPO }

if ($Repo -like "YOUR_*") {
    Write-Host ""
    Write-Host "Set your GitHub repository first." -ForegroundColor Yellow
    Write-Host "Either edit `$Repo in run.ps1, or run:" -ForegroundColor Yellow
    Write-Host '  $env:OPENCODE_PORTABLE_REPO="owner/opencode-portable"' -ForegroundColor Yellow
    Write-Host ""
    exit 1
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

    $p = Start-Process -FilePath $exe -ArgumentList $launcherArgs -Wait -PassThru
    $code = $p.ExitCode
}
catch {
    Write-Host ""
    Write-Host "Failed: $_" -ForegroundColor Red
    $code = 1
}
finally {
    Start-Sleep -Milliseconds 800
    Remove-Item -LiteralPath $dir -Recurse -Force -ErrorAction SilentlyContinue
}

exit $code
