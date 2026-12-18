<#
  Builds, on Windows, out\release\RapidBridge-<version>-x64.exe: the one file
  to ship. It holds the MSI and a copy of Rapid Bridge Setup (launcher\): it
  starts as the person signed in, asks for administrator rights once, and
  runs Setup's installer window, which installs the MSI and goes on to the
  programs, the bank and the keys. The MSI itself,
  out\RapidBridge-<version>-x64.msi, is a step on the way; the .exe's
  /extract writes it out for Group Policy.

  Needs the .NET 8 SDK, WiX 5 (dotnet tool install --global wix --version 5.0.2)
  and, for the .exe, Go.
  The bridge itself is built with Go, on any machine:
    GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o installer/out/rapid-bridge.exe ./cmd/main.go

  The setup app (setup-app/) is built the same way; see setup-app/README.md.

  .\build.ps1 -Version 1.2.0 [-Exe out\rapid-bridge.exe] [-SetupExe out\RapidBridgeSetup.exe] [-MsiOnly]
#>
param(
  [Parameter(Mandatory = $true)][string]$Version,
  [string]$Exe = "out\rapid-bridge.exe",
  [string]$SetupExe = "out\RapidBridgeSetup.exe",
  [switch]$MsiOnly
)
$ErrorActionPreference = "Stop"
Set-Location $PSScriptRoot

$Exe = (Resolve-Path $Exe).Path
$SetupExe = (Resolve-Path $SetupExe).Path
$out = Join-Path $PSScriptRoot "out"
New-Item -ItemType Directory -Force $out | Out-Null

dotnet build CustomActions\CustomActions.csproj -c Release -p:Platform=x64 -o "$out\ca" --nologo -v q
if ($LASTEXITCODE -ne 0) { throw "custom action build failed" }
$ca = Join-Path $out "ca\RapidBridge.CustomActions.CA.dll"

foreach ($ext in "WixToolset.UI.wixext/5.0.2", "WixToolset.Util.wixext/5.0.2") {
  wix extension add -g $ext | Out-Null
}

$msi = Join-Path $out "RapidBridge-$Version-x64.msi"
wix build -arch x64 `
  -ext WixToolset.UI.wixext -ext WixToolset.Util.wixext `
  -d Version=$Version -d BridgeExe=$Exe -d SetupExe=$SetupExe -d CustomActionsDll=$ca `
  Package.wxs UI.wxs -o $msi
if ($LASTEXITCODE -ne 0) { throw "wix build failed" }
Write-Host "Built $msi"
if ($MsiOnly) { return }

# The launcher embeds the MSI and Setup, so it is built after them. Same
# icon as Setup.
# Its manifest doesn't ask for administrator rights: it starts as the person
# signed in and asks for them for its /elevated part only.
if (-not (Get-Command go -ErrorAction SilentlyContinue)) { throw "Go is needed for the installer .exe (or pass -MsiOnly)" }
$launcher = Join-Path $PSScriptRoot "launcher"
$icon = (Resolve-Path (Join-Path $PSScriptRoot "..\setup-app\build\icon.png")).Path
$release = Join-Path $out "release"
New-Item -ItemType Directory -Force $release | Out-Null
$installer = Join-Path $release "RapidBridge-$Version-x64.exe"
Copy-Item $msi (Join-Path $launcher "package.msi") -Force
Copy-Item $SetupExe (Join-Path $launcher "RapidBridgeSetup.exe") -Force
$oldArch = $env:GOARCH
Push-Location $launcher
try {
  # Go reports progress on stderr, which Windows PowerShell 5.1 would treat
  # as a failure; the exit codes are checked instead.
  $ErrorActionPreference = "Continue"
  go run github.com/tc-hib/go-winres@v0.3.3 simply `
    --icon $icon --manifest gui --arch amd64 `
    --product-name "Rapid Bridge" --file-description "Rapid Bridge installer" `
    --product-version $Version --file-version $Version `
    --original-filename (Split-Path -Leaf $installer) --copyright "Rara Labs" `
    --out rsrc
  if ($LASTEXITCODE -ne 0) { throw "go-winres failed" }
  $env:GOARCH = "amd64"
  go build -trimpath -tags withmsi -ldflags "-H windowsgui -s -w -X main.version=$Version" -o $installer .
  if ($LASTEXITCODE -ne 0) { throw "go build failed" }
}
finally {
  $ErrorActionPreference = "Stop"
  $env:GOARCH = $oldArch
  Remove-Item (Join-Path $launcher "package.msi") -ErrorAction SilentlyContinue
  Remove-Item (Join-Path $launcher "RapidBridgeSetup.exe") -ErrorAction SilentlyContinue
  Pop-Location
}
Write-Host "Built $installer"
