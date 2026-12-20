# Builds the eGNnet Windows installer (eGNnet-Setup-<version>.exe) with Inno Setup.
#
#   pwsh installer/build-installer.ps1 -Exe dist/eGNnet.exe -Icon dist/eGNnet.ico `
#        -Version 0.4.1+build.13.abc1234 -OutputName eGNnet-Setup-0.4.1 -OutDir dist
#
# Runs on GitHub's windows-latest runners. Uses Inno Setup 6 if it is already
# installed, otherwise installs it with Chocolatey.
param(
  [Parameter(Mandatory)] [string] $Exe,
  [Parameter(Mandatory)] [string] $Icon,
  [Parameter(Mandatory)] [string] $Version,
  [Parameter(Mandatory)] [string] $OutputName,
  [string] $OutDir = 'dist'
)
$ErrorActionPreference = 'Stop'

function Find-Iscc {
  $c = Get-Command ISCC.exe -ErrorAction SilentlyContinue
  if ($c) { return $c.Source }
  foreach ($p in @("${env:ProgramFiles(x86)}\Inno Setup 6\ISCC.exe", "$env:ProgramFiles\Inno Setup 6\ISCC.exe", "$env:LOCALAPPDATA\Programs\Inno Setup 6\ISCC.exe")) {
    if ($p -and (Test-Path $p)) { return $p }
  }
  return $null
}

$iscc = Find-Iscc
if (-not $iscc) {
  Write-Host 'Inno Setup not found; installing with Chocolatey'
  choco install innosetup -y --no-progress | Out-Host
  $iscc = Find-Iscc
  if (-not $iscc) { throw 'Inno Setup (ISCC.exe) is not available' }
}
Write-Host "Using $iscc"

# "0.4.1+build.13.abc" / "0.4.1-dev+abc.5" -> "0.4.1" for the file version fields.
$numeric = ($Version -split '[-+]')[0]

New-Item -ItemType Directory -Force -Path $OutDir | Out-Null
$script = Join-Path $PSScriptRoot 'eGNnet.iss'
& $iscc /Q `
  "/DAppVersion=$Version" `
  "/DAppVersionNumeric=$numeric" `
  "/DSourceExe=$((Resolve-Path $Exe).Path)" `
  "/DIconFile=$((Resolve-Path $Icon).Path)" `
  "/DOutputName=$OutputName" `
  "/O$((Resolve-Path $OutDir).Path)" `
  $script
if ($LASTEXITCODE -ne 0) { throw "ISCC failed with exit code $LASTEXITCODE" }
$out = Join-Path $OutDir "$OutputName.exe"
if (-not (Test-Path $out)) { throw "installer not produced: $out" }
Write-Host "Built $out ($([math]::Round((Get-Item $out).Length / 1MB, 1)) MB)"
