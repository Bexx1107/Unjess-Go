<#
.SYNOPSIS
    Unjess (unjess.si) Clean Go + Rust + Native Installer Build Script
.DESCRIPTION
    Builds the complete Unjess stack from source:
    1. Verifies modular Desktop UI assets in daemon\internal\api\web\ (embedded via go:embed all:web)
    2. Compiles daemon\unjessd.exe (Go daemon) with -trimpath -ldflags="-s -w -buildid="
    2b. Compiles daemon\unjess-cli.exe (Go CLI -> bin\unjess.exe) with -trimpath -ldflags="-s -w -buildid="
    3. Compiles crates\unjess-desktop (Unjess.exe Rust Desktop Shell) with --remap-path-prefix
    4. Compiles native Unjess-Uninstall.exe & Unjess-Setup.exe with -trimpath -ldflags="-s -w -H=windowsgui -buildid="
    5. Calculates SHA-256 of Unjess.exe and updates version.json
.PARAMETER SkipRust
    Skip Rust desktop compilation if only updating daemon/installer.
#>

param(
    [Parameter(Mandatory = $false)]
    [switch]$SkipRust,
    [Parameter(Mandatory = $false)]
    [switch]$SkipLocalInstall
)

$ErrorActionPreference = "Stop"

Write-Host "==========================================================" -ForegroundColor Cyan
Write-Host "  UNJESS NATIVE BUILD PIPELINE (Go + Rust + Installer)   " -ForegroundColor Green
Write-Host "==========================================================" -ForegroundColor Cyan

if (-not $SkipLocalInstall) {
    Get-Process -Name "Unjess*", "unjess*" -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
    Start-Sleep -Milliseconds 400
}

$RepoRoot = $PSScriptRoot
$distDir = Join-Path $RepoRoot "dist"
$binDir = Join-Path $RepoRoot "bin"
$distBinDir = Join-Path $distDir "bin"
$daemonDir = Join-Path $RepoRoot "daemon"
$cratesDir = Join-Path $RepoRoot "crates\unjess-desktop"
$assetsDir = Join-Path $RepoRoot "assets"

if (-not (Test-Path $distDir)) {
    New-Item -ItemType Directory -Path $distDir -Force | Out-Null
}
if (-not (Test-Path $binDir)) {
    New-Item -ItemType Directory -Path $binDir -Force | Out-Null
}
if (-not (Test-Path $distBinDir)) {
    New-Item -ItemType Directory -Path $distBinDir -Force | Out-Null
}

# 1. Verify modular embedded web UI assets
Write-Host "`n[1/5] Verifying modular Desktop UI assets (daemon\internal\api\web)..." -ForegroundColor Yellow
$webIndex = Join-Path $daemonDir "internal\api\web\index.html"
if (Test-Path $webIndex) {
    $cssCount = (Get-ChildItem (Join-Path $daemonDir "internal\api\web\assets\css") -Filter *.css -ErrorAction SilentlyContinue).Count
    $jsCount = (Get-ChildItem (Join-Path $daemonDir "internal\api\web\assets\js") -Filter *.js -ErrorAction SilentlyContinue).Count
    Write-Host "  -> Verified web/index.html ($cssCount CSS, $jsCount JS modules)" -ForegroundColor Green
} else {
    throw "Desktop UI index.html not found at $webIndex"
}

# 2. Build daemon\unjessd.exe
Write-Host "`n[2/5] Building Go daemon (unjessd.exe)..." -ForegroundColor Yellow
Push-Location $daemonDir
try {
    & go build -trimpath -ldflags="-s -w -H=windowsgui -buildid=" -o unjessd.exe ./cmd/unjessd
    if ($LASTEXITCODE -ne 0) { throw "go build unjessd failed with exit code $LASTEXITCODE" }
    $unjessdExe = Join-Path $daemonDir "unjessd.exe"
    Copy-Item $unjessdExe (Join-Path $distDir "unjessd.exe") -Force
    Copy-Item $unjessdExe (Join-Path $RepoRoot "unjessd.exe") -Force
    Write-Host "  -> Built daemon\unjessd.exe ($([math]::Round((Get-Item $unjessdExe).Length / 1MB, 2)) MB)" -ForegroundColor Green
} finally {
    Pop-Location
}

# 2b. Build Go CLI (bin\unjess.exe)
Write-Host "`n[2b/5] Building Go CLI (bin\unjess.exe)..." -ForegroundColor Yellow
Push-Location $daemonDir
try {
    & go build -trimpath -ldflags="-s -w -buildid=" -o unjess-cli.exe ./cmd/unjess-cli
    if ($LASTEXITCODE -ne 0) { throw "go build unjess-cli failed with exit code $LASTEXITCODE" }
    $cliExe = Join-Path $daemonDir "unjess-cli.exe"
    Copy-Item $cliExe (Join-Path $binDir "unjess.exe") -Force
    Copy-Item $cliExe (Join-Path $distBinDir "unjess.exe") -Force
    Copy-Item $cliExe (Join-Path $distDir "unjess-cli.exe") -Force

    $installerCmdDir = Join-Path $daemonDir "cmd\installer"
    if (-not (Test-Path $installerCmdDir)) {
        New-Item -ItemType Directory -Path $installerCmdDir -Force | Out-Null
    }
    Copy-Item $cliExe (Join-Path $installerCmdDir "unjess-cli.exe") -Force
    Write-Host "  -> Built bin\unjess.exe ($([math]::Round((Get-Item $cliExe).Length / 1MB, 2)) MB)" -ForegroundColor Green
} finally {
    Pop-Location
}

# 3. Build crates\unjess-desktop (Unjess.exe)
Write-Host "`n[3/5] Building Rust desktop shell (Unjess.exe)..." -ForegroundColor Yellow
if (-not $SkipRust) {
    Push-Location $cratesDir
    try {
        $userHome = $env:USERPROFILE
        $env:RUSTFLAGS = "--remap-path-prefix=$RepoRoot=/unjess --remap-path-prefix=$userHome=/builder"
        & cargo build --release
        if ($LASTEXITCODE -ne 0) { throw "cargo build unjess-desktop failed with exit code $LASTEXITCODE" }
        $rustTarget = Join-Path $cratesDir "target\release\unjess-desktop.exe"
        if (-not (Test-Path $rustTarget)) { throw "Expected binary not found at $rustTarget" }
        Copy-Item $rustTarget (Join-Path $RepoRoot "unjess-desktop.exe") -Force
        Copy-Item $rustTarget (Join-Path $distDir "Unjess.exe") -Force
        Write-Host "  -> Built Unjess.exe ($([math]::Round((Get-Item (Join-Path $distDir "Unjess.exe")).Length / 1MB, 2)) MB)" -ForegroundColor Green
    } finally {
        Pop-Location
    }
} else {
    Write-Host "  -> Skipping Rust compilation as requested, using existing Unjess.exe" -ForegroundColor Gray
}

# 4. Build native Uninstaller and Installer
Write-Host "`n[4/5] Building native Uninstaller & Installer..." -ForegroundColor Yellow
Push-Location $daemonDir
try {
    # Ensure staging folder exists
    $installerCmdDir = Join-Path $daemonDir "cmd\installer"
    
    # Copy icon into installer staging
    $iconSrc = Join-Path $assetsDir "unjess_icon.ico"
    if (Test-Path $iconSrc) {
        Copy-Item $iconSrc (Join-Path $installerCmdDir "unjess_icon.ico") -Force
    }

    # Build uninstaller directly into installer staging directory
    $uninstallerExe = Join-Path $installerCmdDir "Unjess-Uninstall.exe"
    & go build -trimpath -ldflags="-s -w -H=windowsgui -buildid=" -o $uninstallerExe ./cmd/uninstaller
    if ($LASTEXITCODE -ne 0) { throw "go build uninstaller failed with exit code $LASTEXITCODE" }
    Copy-Item $uninstallerExe (Join-Path $distDir "Unjess-Uninstall.exe") -Force
    Write-Host "  -> Built Unjess-Uninstall.exe ($([math]::Round((Get-Item $uninstallerExe).Length / 1MB, 2)) MB)" -ForegroundColor Green

    # Stage Unjess.exe for the installer embedding
    $unjessDesktopDist = Join-Path $distDir "Unjess.exe"
    if (-not (Test-Path $unjessDesktopDist)) {
        $candidate1 = Join-Path $RepoRoot "..\releases\Unjess.exe"
        if (Test-Path $candidate1) {
            Copy-Item $candidate1 $unjessDesktopDist -Force
        }
    }
    if (Test-Path $unjessDesktopDist) {
        Copy-Item $unjessDesktopDist (Join-Path $installerCmdDir "Unjess.exe") -Force
    } else {
        throw "Cannot build installer: $unjessDesktopDist not found. Run without -SkipRust to compile."
    }

    # Ensure unjess-cli.exe is staged for installer embedding
    $stagedCli = Join-Path $installerCmdDir "unjess-cli.exe"
    if (-not (Test-Path $stagedCli)) {
        $distCli = Join-Path $distDir "unjess-cli.exe"
        if (Test-Path $distCli) {
            Copy-Item $distCli $stagedCli -Force
        } elseif (Test-Path (Join-Path $binDir "unjess.exe")) {
            Copy-Item (Join-Path $binDir "unjess.exe") $stagedCli -Force
        }
    }

    # Ensure unjessd.exe is staged for installer embedding
    $stagedDaemon = Join-Path $installerCmdDir "unjessd.exe"
    if (-not (Test-Path $stagedDaemon)) {
        $distDaemon = Join-Path $distDir "unjessd.exe"
        if (Test-Path $distDaemon) {
            Copy-Item $distDaemon $stagedDaemon -Force
        } elseif (Test-Path (Join-Path $daemonDir "unjessd.exe")) {
            Copy-Item (Join-Path $daemonDir "unjessd.exe") $stagedDaemon -Force
        }
    }

    # Ensure WebView2Loader.dll is staged for installer embedding
    $stagedWebView2 = Join-Path $installerCmdDir "WebView2Loader.dll"
    if (-not (Test-Path $stagedWebView2)) {
        $distWebView2 = Join-Path $distDir "WebView2Loader.dll"
        if (Test-Path $distWebView2) {
            Copy-Item $distWebView2 $stagedWebView2 -Force
        } else {
            $cargoWebView2 = Get-ChildItem -Path (Join-Path $cratesDir "target\release\build") -Filter "WebView2Loader.dll" -Recurse -ErrorAction SilentlyContinue | Where-Object { $_.DirectoryName -like "*\x64" } | Select-Object -First 1
            if ($cargoWebView2) {
                Copy-Item $cargoWebView2.FullName $stagedWebView2 -Force
                Copy-Item $cargoWebView2.FullName $distWebView2 -Force
            }
        }
    }

    # Build installer
    $setupExe = Join-Path $distDir "Unjess-Setup.exe"
    & go build -trimpath -ldflags="-s -w -H=windowsgui -buildid=" -o $setupExe ./cmd/installer
    if ($LASTEXITCODE -ne 0) { throw "go build installer failed with exit code $LASTEXITCODE" }
    Write-Host "  -> Built Unjess-Setup.exe ($([math]::Round((Get-Item $setupExe).Length / 1MB, 2)) MB)" -ForegroundColor Green

    # Clean up staged installer binaries
    Remove-Item (Join-Path $installerCmdDir "unjess-cli.exe") -Force -ErrorAction SilentlyContinue
    Remove-Item (Join-Path $installerCmdDir "unjessd.exe") -Force -ErrorAction SilentlyContinue
    Remove-Item (Join-Path $installerCmdDir "WebView2Loader.dll") -Force -ErrorAction SilentlyContinue
} finally {
    Pop-Location
}

# 5. Deploy to ..\releases and update SHA-256 in version.json
Write-Host "`n[5/5] Checking release targets & updating SHA-256..." -ForegroundColor Yellow
$releasesDir = Join-Path $RepoRoot "..\releases"
$targetExe = Join-Path $distDir "Unjess.exe"
$sha256 = (Get-FileHash -Path $targetExe -Algorithm SHA256).Hash.ToLower()
Write-Host "  -> Unjess.exe SHA-256: $sha256" -ForegroundColor Cyan

# List of candidate release directories to update if they exist
$destinations = @(
    $releasesDir,
    $env:UNJESS_RELEASE_DIR
) | Where-Object { $_ -and (Test-Path $_) } | Select-Object -Unique

$repoManifestPath = Join-Path $RepoRoot "version.json"
if (Test-Path $repoManifestPath) {
    try {
        $utf8NoBom = New-Object System.Text.UTF8Encoding($false)
        $daemonExeDist = Join-Path $distDir "unjessd.exe"
        $cliExeDist = Join-Path $distDir "unjess-cli.exe"
        $setupExeDist = Join-Path $distDir "Unjess-Setup.exe"
        $wv2DllDist = Join-Path $distDir "WebView2Loader.dll"
        $portableZipDist = Join-Path $distDir "Unjess-Portable-win64.zip"

        $daemonSha = (Get-FileHash -Path $daemonExeDist -Algorithm SHA256).Hash.ToLower()
        $cliSha = (Get-FileHash -Path $cliExeDist -Algorithm SHA256).Hash.ToLower()
        $setupSha = (Get-FileHash -Path $setupExeDist -Algorithm SHA256).Hash.ToLower()
        $wv2Sha = if (Test-Path $wv2DllDist) { (Get-FileHash -Path $wv2DllDist -Algorithm SHA256).Hash.ToLower() } else { $null }
        $portableSha = if (Test-Path $portableZipDist) { (Get-FileHash -Path $portableZipDist -Algorithm SHA256).Hash.ToLower() } else { $null }

        $repoRaw = [System.IO.File]::ReadAllText($repoManifestPath, [System.Text.Encoding]::UTF8).TrimStart([char]0xFEFF)
        $repoManifest = $repoRaw | ConvertFrom-Json
        $ver = ([string]$repoManifest.version).Trim().TrimStart('v', 'V')
        $baseUrl = "https://github.com/Bexx1107/Unjess-Go/releases/download/v$ver"

        function Set-ManifestProp($obj, [string]$name, $value) {
            if ($null -eq $value) { return }
            if ($obj.PSObject.Properties[$name]) {
                $obj.PSObject.Properties[$name].Value = $value
            } else {
                $obj | Add-Member -NotePropertyName $name -NotePropertyValue $value -Force
            }
        }

        function Remove-ManifestProp($obj, [string]$name) {
            if ($obj.PSObject.Properties[$name]) {
                $obj.PSObject.Properties.Remove($name) | Out-Null
            }
        }

        # Remove legacy duplicate Windows SHA-256 keys
        foreach ($staleKey in @("cli_windows_amd64_sha256", "daemon_windows_amd64_sha256", "setup_windows_amd64_sha256")) {
            Remove-ManifestProp $repoManifest $staleKey
        }

        # Sync canonical release URLs
        Set-ManifestProp $repoManifest "version" $ver
        Set-ManifestProp $repoManifest "download_url" "$baseUrl/Unjess.exe"
        Set-ManifestProp $repoManifest "installer_url" "$baseUrl/Unjess-Setup.exe"
        Set-ManifestProp $repoManifest "portable_url" "$baseUrl/Unjess-Portable-win64.zip"
        Set-ManifestProp $repoManifest "webview2_loader_url" "$baseUrl/WebView2Loader.dll"
        Set-ManifestProp $repoManifest "daemon_url" "$baseUrl/unjessd.exe"
        Set-ManifestProp $repoManifest "cli_url" "$baseUrl/unjess-cli.exe"
        Set-ManifestProp $repoManifest "desktop_linux_amd64_url" "$baseUrl/unjess-linux-desktop-amd64"
        Set-ManifestProp $repoManifest "cli_linux_amd64_url" "$baseUrl/unjess-linux-amd64"
        Set-ManifestProp $repoManifest "cli_linux_arm64_url" "$baseUrl/unjess-linux-arm64"
        Set-ManifestProp $repoManifest "daemon_linux_amd64_url" "$baseUrl/unjessd-linux-amd64"
        Set-ManifestProp $repoManifest "daemon_linux_arm64_url" "$baseUrl/unjessd-linux-arm64"

        # Sync canonical SHA-256 digests for all built Windows assets
        Set-ManifestProp $repoManifest "sha256" $sha256
        Set-ManifestProp $repoManifest "desktop_sha256" $sha256
        Set-ManifestProp $repoManifest "daemon_sha256" $daemonSha
        Set-ManifestProp $repoManifest "cli_sha256" $cliSha
        Set-ManifestProp $repoManifest "installer_sha256" $setupSha
        if ($wv2Sha) { Set-ManifestProp $repoManifest "webview2_loader_sha256" $wv2Sha }
        if ($portableSha) { Set-ManifestProp $repoManifest "portable_sha256" $portableSha }

        # Sync Linux SHA-256 digests if Linux artifacts are present in dist\
        $linuxMap = @{
            "unjess-linux-desktop-amd64" = "desktop_linux_amd64_sha256"
            "unjess-linux-amd64"         = "cli_linux_amd64_sha256"
            "unjess-linux-arm64"         = "cli_linux_arm64_sha256"
            "unjessd-linux-amd64"        = "daemon_linux_amd64_sha256"
            "unjessd-linux-arm64"        = "daemon_linux_arm64_sha256"
        }
        foreach ($assetName in $linuxMap.Keys) {
            $assetPath = Join-Path $distDir $assetName
            if (Test-Path $assetPath) {
                $assetSha = (Get-FileHash -Path $assetPath -Algorithm SHA256).Hash.ToLower()
                Set-ManifestProp $repoManifest $linuxMap[$assetName] $assetSha
            }
        }

        $repoOut = (($repoManifest | ConvertTo-Json -Depth 10) -replace "\r\n", "\n") + "`n"
        [System.IO.File]::WriteAllText($repoManifestPath, $repoOut, $utf8NoBom)
        Write-Host "  -> Updated version.json (v$ver, UTF-8 no BOM)" -ForegroundColor Green

        # Keep fallback version & SHA-256 hashes synchronized across installer scripts
        function Update-InstallerFile([string]$path, [hashtable]$replacements, [bool]$useLF) {
            if (-not (Test-Path $path)) { return }
            $txt = [System.IO.File]::ReadAllText($path, [System.Text.Encoding]::UTF8).TrimStart([char]0xFEFF)
            foreach ($pattern in $replacements.Keys) {
                $txt = [System.Text.RegularExpressions.Regex]::Replace($txt, $pattern, $replacements[$pattern])
            }
            if ($useLF) {
                $txt = ($txt -replace "\r\n", "\n")
            }
            [System.IO.File]::WriteAllText($path, $txt, $utf8NoBom)
            Write-Host "  -> Updated fallback hash/version in $(Split-Path $path -Leaf)" -ForegroundColor Green
        }

        Update-InstallerFile (Join-Path $RepoRoot "install.ps1") @{
            '\$fallbackVersion\s*=\s*"[^"]+"' = "`$fallbackVersion = `"$ver`""
            '\$fallbackHash\s*=\s*"[^"]+"'    = "`$fallbackHash = `"$setupSha`""
        } $false

        Update-InstallerFile (Join-Path $RepoRoot "install-cli.ps1") @{
            '\$fallbackVersion\s*=\s*"[^"]+"' = "`$fallbackVersion = `"$ver`""
            '\$fallbackHash\s*=\s*"[^"]+"'    = "`$fallbackHash = `"$cliSha`""
        } $false

        $shDesktopSha = if ($repoManifest.PSObject.Properties["desktop_linux_amd64_sha256"]) { [string]$repoManifest.desktop_linux_amd64_sha256 } else { $null }
        if ($shDesktopSha) {
            Update-InstallerFile (Join-Path $RepoRoot "install.sh") @{
                'FALLBACK_VERSION="[^"]+"' = "FALLBACK_VERSION=`"$ver`""
                'FALLBACK_HASH="[^"]+"'    = "FALLBACK_HASH=`"$shDesktopSha`""
            } $true
        }

        $shCliAmd64Sha = if ($repoManifest.PSObject.Properties["cli_linux_amd64_sha256"]) { [string]$repoManifest.cli_linux_amd64_sha256 } else { $null }
        $shCliArm64Sha = if ($repoManifest.PSObject.Properties["cli_linux_arm64_sha256"]) { [string]$repoManifest.cli_linux_arm64_sha256 } else { $null }
        $cliShReplacements = @{ 'FALLBACK_VERSION="[^"]+"' = "FALLBACK_VERSION=`"$ver`"" }
        if ($shCliAmd64Sha) { $cliShReplacements['FALLBACK_HASH_AMD64="[^"]+"'] = "FALLBACK_HASH_AMD64=`"$shCliAmd64Sha`"" }
        if ($shCliArm64Sha) { $cliShReplacements['FALLBACK_HASH_ARM64="[^"]+"'] = "FALLBACK_HASH_ARM64=`"$shCliArm64Sha`"" }
        Update-InstallerFile (Join-Path $RepoRoot "install-cli.sh") $cliShReplacements $true
    } catch {
        Write-Warning "Failed to update repo version.json / installers : $_"
    }
}

foreach ($dest in $destinations) {
    Write-Host "  -> Syncing binaries to $dest..." -ForegroundColor Green
    Copy-Item (Join-Path $distDir "Unjess.exe") (Join-Path $dest "Unjess.exe") -Force
    Copy-Item (Join-Path $distDir "unjessd.exe") (Join-Path $dest "unjessd.exe") -Force
    Copy-Item (Join-Path $distDir "Unjess-Uninstall.exe") (Join-Path $dest "Unjess-Uninstall.exe") -Force
    Copy-Item (Join-Path $distDir "Unjess-Setup.exe") (Join-Path $dest "Unjess-Setup.exe") -Force
    if (Test-Path (Join-Path $distDir "unjess-cli.exe")) {
        Copy-Item (Join-Path $distDir "unjess-cli.exe") (Join-Path $dest "unjess-cli.exe") -Force
    }
    $destBin = Join-Path $dest "bin"
    if (Test-Path (Join-Path $distBinDir "unjess.exe")) {
        if (-not (Test-Path $destBin)) { New-Item -ItemType Directory -Path $destBin -Force | Out-Null }
        Copy-Item (Join-Path $distBinDir "unjess.exe") (Join-Path $destBin "unjess.exe") -Force
    }

    $manifestPath = Join-Path $dest "version.json"
    if (Test-Path $repoManifestPath) {
        Copy-Item $repoManifestPath $manifestPath -Force
        Write-Host "  -> Synced version.json (v$($repoManifest.version) + sha256) to $manifestPath" -ForegroundColor Green
    }
}

# Also update local installed locations (%LOCALAPPDATA%\Programs\Unjess, %LOCALAPPDATA%\Unjess, and Unjess-Go-src\dist) if present
if (-not $SkipLocalInstall) {
    $localInstallDirs = @(
        "$env:LOCALAPPDATA\Programs\Unjess",
        "$env:LOCALAPPDATA\Unjess",
        "$env:USERPROFILE\Unjess-Go-src\dist"
    ) | Where-Object { $_ -and (Test-Path $_) } | Select-Object -Unique

    foreach ($instDir in $localInstallDirs) {
        Write-Host "  -> Updating installed binaries in $instDir..." -ForegroundColor Green
        Copy-Item (Join-Path $distDir "Unjess.exe") (Join-Path $instDir "Unjess.exe") -Force -ErrorAction SilentlyContinue
        Copy-Item (Join-Path $distDir "Unjess.exe") (Join-Path $instDir "unjess-desktop.exe") -Force -ErrorAction SilentlyContinue
        Copy-Item (Join-Path $distDir "unjessd.exe") (Join-Path $instDir "unjessd.exe") -Force -ErrorAction SilentlyContinue
        Copy-Item (Join-Path $distDir "Unjess-Uninstall.exe") (Join-Path $instDir "Unjess-Uninstall.exe") -Force -ErrorAction SilentlyContinue
        if (Test-Path (Join-Path $distDir "unjess-cli.exe")) {
            Copy-Item (Join-Path $distDir "unjess-cli.exe") (Join-Path $instDir "unjess-cli.exe") -Force -ErrorAction SilentlyContinue
        }
        $instBin = Join-Path $instDir "bin"
        if (Test-Path (Join-Path $distBinDir "unjess.exe")) {
            if (-not (Test-Path $instBin)) { New-Item -ItemType Directory -Path $instBin -Force | Out-Null }
            Copy-Item (Join-Path $distBinDir "unjess.exe") (Join-Path $instBin "unjess.exe") -Force -ErrorAction SilentlyContinue
        }
    }
} else {
    Write-Host "  -> Skipping local install directory updates (-SkipLocalInstall)" -ForegroundColor Gray
}

Write-Host "`n==========================================================" -ForegroundColor Green
Write-Host "  BUILD SUCCESSFUL! All targets up to date." -ForegroundColor Green
Write-Host "==========================================================" -ForegroundColor Cyan
