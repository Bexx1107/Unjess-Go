# Unjess Windows PowerShell One-Line Installer
$ErrorActionPreference = 'Stop'

$repo = "Bexx1107/Unjess-Go"
$assetName = "Unjess-Setup.exe"
$fallbackVersion = "3.4.0"
$fallbackHash = "cb28f1aeb642cd4fc997b520873e5122b5745a9f718eaa15cc251232c2cc97ed"
$fallbackUrl = "https://github.com/$repo/releases/download/v$fallbackVersion/$assetName"

[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12 -bor [Net.SecurityProtocolType]::Tls13

$resolvedVersion = $null
$installerUrl = $null
$expectedHash = $null
$metadataSource = $null

function Test-Sha256Hex([string]$h) {
    return ($h -match '^[0-9a-f]{64}$')
}

# 1. Authoritative lookup: GitHub Releases API latest (native sha256 digest)
try {
    $headers = @{ "User-Agent" = "unjess-installer"; "Accept" = "application/vnd.github+json" }
    $rel = Invoke-RestMethod -Uri "https://api.github.com/repos/$repo/releases/latest" -Headers $headers -TimeoutSec 8
    $asset = $rel.assets | Where-Object { $_.name -eq $assetName } | Select-Object -First 1
    if ($asset -and $asset.browser_download_url -and $asset.digest) {
        $d = ([string]$asset.digest).Trim().ToLower() -replace '^sha256:', ''
        if (Test-Sha256Hex $d) {
            $resolvedVersion = ([string]$rel.tag_name).Trim().TrimStart('v', 'V')
            $installerUrl = [string]$asset.browser_download_url
            $expectedHash = $d
            $metadataSource = "GitHub Releases API"
        }
    }
} catch {}

# 2. Secondary lookup: unjess.si version.json manifest
if (-not $expectedHash) {
    try {
        $raw = (New-Object System.Net.WebClient).DownloadString("https://unjess.si/releases/version.json").TrimStart([char]0xFEFF)
        $manifest = $raw | ConvertFrom-Json
        $d = ([string]$manifest.installer_sha256).Trim().ToLower() -replace '^sha256:', ''
        if ($manifest.installer_url -and (Test-Sha256Hex $d)) {
            $resolvedVersion = ([string]$manifest.version).Trim().TrimStart('v', 'V')
            $installerUrl = [string]$manifest.installer_url
            $expectedHash = $d
            $metadataSource = "unjess.si manifest"
        }
    } catch {}
}

# 3. Fallback: pinned release & verified SHA-256 embedded in this script
if (-not $expectedHash) {
    $resolvedVersion = $fallbackVersion
    $installerUrl = $fallbackUrl
    $expectedHash = $fallbackHash.ToLower()
    $metadataSource = "pinned fallback"
}

if (-not (Test-Sha256Hex $expectedHash)) {
    Write-Host "Security error: missing or invalid expected SHA-256 digest." -ForegroundColor Red
    exit 1
}

Write-Host "==================================================" -ForegroundColor Cyan
Write-Host "  UNJESS -- Universal Agentic Coding Harness v$resolvedVersion" -ForegroundColor White
Write-Host "==================================================" -ForegroundColor Cyan
Write-Host ""
Write-Host "Downloading $assetName (digest source: $metadataSource)..." -ForegroundColor Gray

$tempPath = Join-Path $env:TEMP $assetName
(New-Object System.Net.WebClient).DownloadFile($installerUrl, $tempPath)

Write-Host "Verifying SHA-256 integrity..." -ForegroundColor Gray
$actualHash = (Get-FileHash -Path $tempPath -Algorithm SHA256).Hash.ToLower()

if ($actualHash -ne $expectedHash) {
    Write-Host "Security verification failed! Hash mismatch." -ForegroundColor Red
    Write-Host "  Expected: $expectedHash" -ForegroundColor Red
    Write-Host "  Actual  : $actualHash" -ForegroundColor Red
    Remove-Item -Path $tempPath -Force -ErrorAction SilentlyContinue
    exit 1
}

Write-Host "SHA-256 verified successfully." -ForegroundColor Green
Write-Host "Starting installation..." -ForegroundColor Green
Start-Process -FilePath $tempPath
Write-Host "Setup launched! Follow the prompts to complete installation." -ForegroundColor Cyan
