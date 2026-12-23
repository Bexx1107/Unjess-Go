# Unjess CLI Windows PowerShell One-Line Installer
$ErrorActionPreference = 'Stop'

$repo = "Bexx1107/Unjess-Go"
$assetName = "unjess-cli.exe"
$fallbackVersion = "3.4.0"
$fallbackHash = "53d46073e33a03cbfb528e4745591489c77f1e756249fbf60538e926e13a934a"
$fallbackUrl = "https://github.com/$repo/releases/download/v$fallbackVersion/$assetName"
$targetDir = Join-Path $env:USERPROFILE ".unjess\bin"

[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12 -bor [Net.SecurityProtocolType]::Tls13

$resolvedVersion = $null
$cliUrl = $null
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
            $cliUrl = [string]$asset.browser_download_url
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
        $d = ([string]$manifest.cli_sha256).Trim().ToLower() -replace '^sha256:', ''
        if ($manifest.cli_url -and (Test-Sha256Hex $d)) {
            $resolvedVersion = ([string]$manifest.version).Trim().TrimStart('v', 'V')
            $cliUrl = [string]$manifest.cli_url
            $expectedHash = $d
            $metadataSource = "unjess.si manifest"
        }
    } catch {}
}

# 3. Fallback: pinned release & verified SHA-256 embedded in this script
if (-not $expectedHash) {
    $resolvedVersion = $fallbackVersion
    $cliUrl = $fallbackUrl
    $expectedHash = $fallbackHash.ToLower()
    $metadataSource = "pinned fallback"
}

if (-not (Test-Sha256Hex $expectedHash)) {
    Write-Host "Security error: missing or invalid expected SHA-256 digest." -ForegroundColor Red
    exit 1
}

Write-Host "==================================================" -ForegroundColor Cyan
Write-Host "  UNJESS CLI -- Universal Agentic Coding Harness v$resolvedVersion" -ForegroundColor White
Write-Host "==================================================" -ForegroundColor Cyan
Write-Host ""
Write-Host "Downloading $assetName (digest source: $metadataSource)..." -ForegroundColor Gray

if (!(Test-Path -Path $targetDir)) {
    New-Item -ItemType Directory -Path $targetDir -Force | Out-Null
}

$tempPath = Join-Path $env:TEMP $assetName
(New-Object System.Net.WebClient).DownloadFile($cliUrl, $tempPath)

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

# Install as unjess.exe and alias as njss.exe
$targetExe = Join-Path $targetDir "unjess.exe"
$aliasExe = Join-Path $targetDir "njss.exe"

Copy-Item -Path $tempPath -Destination $targetExe -Force
Copy-Item -Path $tempPath -Destination $aliasExe -Force
Remove-Item -Path $tempPath -Force -ErrorAction SilentlyContinue

# Ensure ~/.unjess/bin is in User Environment Path
$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
$paths = if ($userPath) { $userPath -split ";" } else { @() }
if ($paths -notcontains $targetDir) {
    $newPath = if ([string]::IsNullOrWhiteSpace($userPath)) { $targetDir } else { "$userPath;$targetDir" }
    [Environment]::SetEnvironmentVariable("Path", $newPath, "User")
    Write-Host "Added $targetDir to User PATH." -ForegroundColor Gray
}

# Update current session PATH so user can run it immediately
if (($env:PATH -split ";") -notcontains $targetDir) {
    $env:PATH = "$env:PATH;$targetDir"
}

Write-Host ""
Write-Host "[OK] Unjess CLI v$resolvedVersion installed successfully!" -ForegroundColor Green
Write-Host "  Location : $targetExe" -ForegroundColor Gray
Write-Host "  Commands : 'unjess' or 'njss'" -ForegroundColor Cyan
Write-Host ""
Write-Host "Run 'unjess' to launch the agentic coding environment." -ForegroundColor White
