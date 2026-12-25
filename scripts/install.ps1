# Install the latest zeromac release on Windows.
# Usage: irm https://raw.githubusercontent.com/Mrgon134/zeromac/main/scripts/install.ps1 | iex
$ErrorActionPreference = "Stop"

$Repo = "Mrgon134/zeromac"
$ApiUrl = "https://api.github.com/repos/$Repo/releases/latest"
$Asset = "zeromac-windows-amd64.exe"

function Get-WindowsArch {
    $arch = $env:PROCESSOR_ARCHITECTURE
    if ($env:PROCESSOR_ARCHITEW6432) {
        $arch = $env:PROCESSOR_ARCHITEW6432
    }
    switch -Regex ($arch) {
        "^(AMD64|x86_64)$" { return "amd64" }
        "^(ARM64|aarch64)$" { return "arm64" }
        default { throw "Unsupported Windows architecture: $arch" }
    }
}

$detected = Get-WindowsArch
if ($detected -ne "amd64") {
    throw "zeromac currently publishes a Windows amd64 binary only (detected $detected)."
}

Write-Host "Fetching latest zeromac release..."
$headers = @{
    Accept       = "application/vnd.github+json"
    "User-Agent" = "zeromac-install"
}
$release = Invoke-RestMethod -Uri $ApiUrl -Headers $headers
$tag = $release.tag_name
if (-not $tag) {
    throw "Latest release response did not include tag_name. Publish a GitHub Release first."
}

$base = "https://github.com/$Repo/releases/download/$tag"
$tmp = Join-Path ([System.IO.Path]::GetTempPath()) ("zeromac-install-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $tmp | Out-Null

try {
    $binPath = Join-Path $tmp $Asset
    $sumPath = Join-Path $tmp "checksums.txt"
    Write-Host "Downloading $Asset ($tag)..."
    Invoke-WebRequest -Uri "$base/$Asset" -OutFile $binPath -Headers $headers
    Invoke-WebRequest -Uri "$base/checksums.txt" -OutFile $sumPath -Headers $headers

    $expected = $null
    foreach ($line in Get-Content -Path $sumPath) {
        if ($line -match "^\s*([0-9a-fA-F]{64})\s+\*?$([regex]::Escape($Asset))\s*$") {
            $expected = $Matches[1].ToLowerInvariant()
            break
        }
    }
    if (-not $expected) {
        throw "checksums.txt has no entry for $Asset"
    }

    $actual = (Get-FileHash -Path $binPath -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($actual -ne $expected) {
        throw "SHA-256 mismatch for ${Asset}: got $actual, want $expected"
    }
    Write-Host "SHA-256 verified."

    $installDir = Join-Path $env:LOCALAPPDATA "zeromac\bin"
    New-Item -ItemType Directory -Path $installDir -Force | Out-Null
    $dest = Join-Path $installDir "zeromac.exe"
    Copy-Item -Path $binPath -Destination $dest -Force

    $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
    if (-not $userPath) { $userPath = "" }
    $parts = @($userPath -split ";" | Where-Object { $_ -and $_.Trim() -ne "" })
    $already = $false
    foreach ($part in $parts) {
        if ($part.TrimEnd("\") -ieq $installDir.TrimEnd("\")) {
            $already = $true
            break
        }
    }
    if (-not $already) {
        $newPath = if ($userPath.Trim()) { "$userPath;$installDir" } else { $installDir }
        [Environment]::SetEnvironmentVariable("Path", $newPath, "User")
        Write-Host "Added $installDir to your user PATH. Open a new terminal to pick it up."
    }
    if ($env:Path -notlike "*$installDir*") {
        $env:Path = "$installDir;$env:Path"
    }

    Write-Host "Installed $dest"
    & $dest --version
}
finally {
    if (Test-Path $tmp) {
        Remove-Item -Recurse -Force $tmp
    }
}
