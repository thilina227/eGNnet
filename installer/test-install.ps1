# End-to-end test of the eGNnet installer on a Windows machine (used by CI).
#
#   pwsh installer/test-install.ps1 -Setup dist/eGNnet-Setup-0.4.1.exe -ShotDir $env:RUNNER_TEMP
#
#  1. Opens the setup wizard and screenshots it (the desktop-shortcut checkbox).
#  2. Installs silently with the desktop shortcut; checks the install folder,
#     Start menu + desktop shortcuts and the Apps & features (uninstall) entry.
#  3. Starts eGNnet from the Start menu shortcut; the app window must open and
#     the embedded server answer. Screenshot.
#  4. Re-runs setup while eGNnet is open (an upgrade): setup must close the app
#     and leave a working install.
#  5. Uninstalls while eGNnet is open: the app is closed, program files and
#     shortcuts are removed, and the officer's data folder is kept.
param(
  [Parameter(Mandatory)] [string] $Setup,
  [string] $ShotDir = $env:TEMP
)
$ErrorActionPreference = 'Stop'
$Setup = (Resolve-Path $Setup).Path

$appDir    = Join-Path $env:LOCALAPPDATA 'Programs\eGNnet'
$appExe    = Join-Path $appDir 'eGNnet.exe'
$dataDir   = Join-Path $env:LOCALAPPDATA 'eGNnet'
$startLnk  = Join-Path ([Environment]::GetFolderPath('Programs')) 'eGNnet.lnk'
$deskLnk   = Join-Path ([Environment]::GetFolderPath('Desktop')) 'eGNnet.lnk'
$uninstKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\{6F1C2B7A-3E54-4C8B-9D1A-E6A2B5C0F471}_is1'

Add-Type -AssemblyName System.Windows.Forms, System.Drawing
function Save-Screen([string] $name) {
  $b = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
  $bmp = New-Object System.Drawing.Bitmap $b.Width, $b.Height
  [System.Drawing.Graphics]::FromImage($bmp).CopyFromScreen($b.Location, [System.Drawing.Point]::Empty, $b.Size)
  $path = Join-Path $ShotDir $name
  $bmp.Save($path)
  Write-Host "  screenshot: $path"
}
function Assert($cond, [string] $msg) { if (-not $cond) { throw "FAILED: $msg" } ; Write-Host "  ok: $msg" }
function Get-App { Get-Process eGNnet -ErrorAction SilentlyContinue }
function Wait-Until([scriptblock] $cond, [int] $seconds, [string] $what) {
  for ($i = 0; $i -lt $seconds * 2; $i++) { if (& $cond) { return } ; Start-Sleep -Milliseconds 500 }
  throw "timed out after ${seconds}s waiting for: $what"
}
function Wait-AppWindow {
  Wait-Until { (Get-App | Where-Object { $_.MainWindowTitle -eq 'eGNnet' }) } 60 'eGNnet app window'
  Wait-Until { try { Invoke-RestMethod http://127.0.0.1:8777/api/version -TimeoutSec 2 } catch { $null } } 30 'server /api/version'
}
function Run-Setup([string[]] $extra) {
  $log = Join-Path $ShotDir ("setup-{0}.log" -f (Get-Date -Format 'HHmmss'))
  $p = Start-Process -FilePath $Setup -ArgumentList (@('/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', "/LOG=`"$log`"") + $extra) -PassThru -Wait
  Get-Content $log -Tail 15 | ForEach-Object { Write-Host "    | $_" }
  Assert ($p.ExitCode -eq 0) "setup exit code 0 (got $($p.ExitCode))"
}

Write-Host '1. Setup wizard'
$wiz = Start-Process -FilePath $Setup -PassThru
Start-Sleep -Seconds 8
Save-Screen 'installer-wizard.png'
# Setup.exe runs the wizard in a child "<name>.tmp" process; close both.
Get-Process | Where-Object { $_.ProcessName -like 'eGNnet-Setup*' -or $_.Id -eq $wiz.Id } | Stop-Process -Force -ErrorAction SilentlyContinue
Start-Sleep -Seconds 2

Write-Host '2. Silent install (with desktop shortcut)'
Run-Setup @('/TASKS=desktopicon')
Assert (Test-Path $appExe) "installed $appExe"
Assert (Test-Path $startLnk) "Start menu shortcut $startLnk"
Assert (Test-Path $deskLnk) "desktop shortcut $deskLnk"
$target = (New-Object -ComObject WScript.Shell).CreateShortcut($startLnk).TargetPath
Assert ($target -eq $appExe) "Start menu shortcut points at the app ($target)"
$reg = Get-ItemProperty $uninstKey
Assert ($reg.DisplayName -eq 'eGNnet') "Apps & features entry '$($reg.DisplayName)' version '$($reg.DisplayVersion)'"
Assert (-not (Test-Path 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\{6F1C2B7A-3E54-4C8B-9D1A-E6A2B5C0F471}_is1')) 'per-user install (nothing under HKLM)'

Write-Host '3. Start from the Start menu shortcut'
Start-Process -FilePath $startLnk
Wait-AppWindow
Assert ((Get-App).Path -eq $appExe) 'running copy is the installed exe'
Start-Sleep -Seconds 4
Save-Screen 'installed-app.png'
# Show the desktop (Win+D) so the new desktop shortcut is visible, then restore.
$shell = New-Object -ComObject Shell.Application
$shell.MinimizeAll(); Start-Sleep -Seconds 2
Save-Screen 'desktop-shortcut.png'
$shell.UndoMinimizeALL(); Start-Sleep -Seconds 1
Assert (Test-Path (Join-Path $dataDir 'eGNnet.db')) "app data created in $dataDir"

Write-Host '4. Re-install while the app is open (upgrade)'
Run-Setup @('/TASKS=desktopicon')
Assert (-not (Get-App)) 'setup closed the running app'
Assert (Test-Path $appExe) 'app still installed after upgrade'
Assert (Test-Path (Join-Path $dataDir 'eGNnet.db')) 'data kept after upgrade'

Write-Host '5. Uninstall while the app is open'
Start-Process -FilePath $appExe
Wait-AppWindow
$unins = Join-Path $appDir 'unins000.exe'
Assert (Test-Path $unins) 'uninstaller present'
Start-Process -FilePath $unins -ArgumentList '/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART' -Wait
# The uninstaller hands over to a temporary copy of itself; wait for it to finish.
Wait-Until { -not (Test-Path $unins) } 90 'uninstaller to finish'
Wait-Until { -not (Test-Path $appExe) } 30 'program files removed'
Assert (-not (Get-App)) 'uninstall closed the running app'
Assert (-not (Test-Path $startLnk)) 'Start menu shortcut removed'
Assert (-not (Test-Path $deskLnk)) 'desktop shortcut removed'
Assert (-not (Test-Path $uninstKey)) 'Apps & features entry removed'
Assert (Test-Path (Join-Path $dataDir 'eGNnet.db')) "officer data kept in $dataDir"

Write-Host 'Installer test passed.'
