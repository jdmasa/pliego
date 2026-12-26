# Build Pliego for Windows: bin\pliego.exe (console / browser), bin\pliego-desktop.exe (window) and, when NSIS is
# available, the installer dist\Pliego-Setup-<version>.exe (docs/desktop.md).
#
#   powershell -ExecutionPolicy Bypass -File build\windows\build.ps1 [-Makensis C:\path\to\makensis.exe] [-Version 1.2.3]
#
# -Version (default: server.Version in the source) is written into the programs and the installer name.
#
# The icon and version resources (cmd\pliego\rsrc_windows_*.syso) are committed; regenerate them after changing
# cmd\pliego\winres\winres.json or the icon with:
#   cd cmd\pliego; go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64,arm64
param([string]$Makensis = '', [string]$Version = '')

$ErrorActionPreference = 'Stop'
$root = Resolve-Path (Join-Path $PSScriptRoot '..\..')
Set-Location $root

$version = $Version
if (-not $version) { $version = (Select-String -Path internal\server\server.go -Pattern 'var Version = "([^"]+)"').Matches[0].Groups[1].Value }
$ld = "-s -w -X pliego/internal/server.Version=$version"
Write-Host "Pliego $version"

go build -trimpath -ldflags "$ld" -o bin\pliego.exe ./cmd/pliego
if ($LASTEXITCODE) { exit 1 }
go build -trimpath -ldflags "$ld -H=windowsgui -X main.windowDefault=1" -o bin\pliego-desktop.exe ./cmd/pliego
if ($LASTEXITCODE) { exit 1 }

if (-not $Makensis) {
  $c = Get-Command makensis -ErrorAction SilentlyContinue
  if ($c) { $Makensis = $c.Source }
  elseif (Test-Path "${env:ProgramFiles(x86)}\NSIS\makensis.exe") { $Makensis = "${env:ProgramFiles(x86)}\NSIS\makensis.exe" }
}
if (-not $Makensis) {
  Write-Host 'NSIS (makensis) not found: built the programs only. Install NSIS or pass -Makensis to build the installer.'
  exit 0
}
New-Item -ItemType Directory -Force dist | Out-Null
& $Makensis /V2 "/DVERSION=$version" build\windows\installer.nsi
if ($LASTEXITCODE) { exit 1 }
Get-Item "dist\Pliego-Setup-$version.exe" | Select-Object Name, Length
