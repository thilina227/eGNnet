; eGNnet Windows installer (Inno Setup 6).
;
; Built by CI (installer/build-installer.ps1) from an already-built eGNnet.exe:
;   ISCC.exe /DAppVersion=0.4.1 /DAppVersionNumeric=0.4.1 /DSourceExe=dist\eGNnet.exe /DIconFile=dist\eGNnet.ico
;            /DOutputName=eGNnet-Setup-0.4.1 /Odist installer\eGNnet.iss
;
; What it does
;   - Installs for the current Windows user only, into
;     %LOCALAPPDATA%\Programs\eGNnet. No administrator rights are needed, and the
;     folder stays writable by the officer, so the in-app updater can keep
;     swapping eGNnet.exe in place.
;   - Adds a Start menu entry, an optional desktop shortcut (checkbox) and an
;     uninstaller (Windows Settings -> Apps -> eGNnet -> Uninstall).
;   - Never touches the officer's data (database, pictures, backups, logs) in
;     %LOCALAPPDATA%\eGNnet: uninstalling or reinstalling keeps it.
;   - Warns if the Microsoft Edge WebView2 Runtime is missing (eGNnet then
;     opens in the web browser instead of its own window).

#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif
#ifndef SourceExe
  #define SourceExe "..\dist\eGNnet.exe"
#endif
#ifndef IconFile
  #define IconFile "..\dist\eGNnet.ico"
#endif
#ifndef AppVersionNumeric
  #define AppVersionNumeric "0.0.0"
#endif
#ifndef OutputName
  #define OutputName "eGNnet-Setup-" + AppVersion
#endif

#define AppName "eGNnet"
#define AppExe "eGNnet.exe"
#define WebView2Guid "{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}"

[Setup]
; AppId identifies the installation for upgrades and uninstall. Never change it.
AppId={{6F1C2B7A-3E54-4C8B-9D1A-E6A2B5C0F471}
AppName={#AppName}
AppVersion={#AppVersion}
AppVerName={#AppName} {#AppVersion}
AppPublisher=eGNnet
AppPublisherURL=https://github.com/thilina227/eGNnet
AppSupportURL=https://github.com/thilina227/eGNnet/issues
AppUpdatesURL=https://github.com/thilina227/eGNnet/releases
AppComments=Grama Niladhari division records
VersionInfoVersion={#AppVersionNumeric}
VersionInfoProductVersion={#AppVersionNumeric}
VersionInfoDescription={#AppName} Setup
VersionInfoProductName={#AppName}

; Per-user install, no admin prompt. {autopf} = %LOCALAPPDATA%\Programs here.
PrivilegesRequired=lowest
DefaultDirName={autopf}\{#AppName}
DisableDirPage=yes
DefaultGroupName={#AppName}
DisableProgramGroupPage=yes
UsePreviousAppDir=yes

ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0

WizardStyle=modern
SetupIconFile={#IconFile}
UninstallDisplayIcon={app}\{#AppExe}
UninstallDisplayName={#AppName}
OutputBaseFilename={#OutputName}
Compression=lzma2/max
SolidCompression=yes
; Close a running copy (e.g. one opened in browser mode) before replacing files.
CloseApplications=yes
RestartApplications=no

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"

[CustomMessages]
english.AppIsRunning=eGNnet is open. Setup will close it before continuing.%n%nSave any work you are typing first, then click OK.
english.AppStillRunning=eGNnet is still open. Please close it, then click Retry.
english.NoWebView2=The Microsoft Edge WebView2 Runtime was not found on this computer.%n%nWithout it, eGNnet opens in your web browser instead of its own window. It still works.%n%nOpen the Microsoft download page now?
english.DataKept=eGNnet has been removed.%n%nYour records, pictures and backups were kept in:%n%1%n%nInstalling eGNnet again will use them.

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"

[Files]
Source: "{#SourceExe}"; DestDir: "{app}"; DestName: "{#AppExe}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\{#AppName}"; Filename: "{app}\{#AppExe}"; WorkingDir: "{app}"; Comment: "Grama Niladhari division records"
Name: "{autodesktop}\{#AppName}"; Filename: "{app}\{#AppExe}"; WorkingDir: "{app}"; Comment: "Grama Niladhari division records"; Tasks: desktopicon

[Run]
Filename: "{app}\{#AppExe}"; Description: "{cm:LaunchProgram,{#AppName}}"; Flags: nowait postinstall skipifsilent

[UninstallDelete]
; Leftovers from in-app updates (the previous exe and partial downloads).
; The data folder %LOCALAPPDATA%\eGNnet is deliberately NOT listed here.
Type: files; Name: "{app}\{#AppExe}.old"
Type: files; Name: "{app}\.egnnet-update-*.tmp"

[Code]
const
  WM_CLOSE = $0010;

function AppWindow(): HWND;
begin
  { ui_windows.go titles the app window exactly "eGNnet". }
  Result := FindWindowByWindowName('{#AppName}');
end;

{ True while an eGNnet.exe process is still running. The window goes away
  first; the process then needs a moment to stop its server and close the
  database, and until it exits Setup cannot replace the exe. }
function AppProcessRunning(): Boolean;
var
  Locator, Service, List: Variant;
begin
  Result := False;
  try
    Locator := CreateOleObject('WbemScripting.SWbemLocator');
    Service := Locator.ConnectServer('.', 'root\CIMV2');
    List := Service.ExecQuery('SELECT ProcessId FROM Win32_Process WHERE Name = ''{#AppExe}''');
    Result := List.Count > 0;
  except
    Result := False;
  end;
end;

{ After the window has closed, wait up to 15 seconds for the process to exit. }
procedure WaitForAppExit();
var
  I: Integer;
begin
  for I := 1 to 30 do
  begin
    if not AppProcessRunning() then
      exit;
    Sleep(500);
  end;
end;

function IsSilent(): Boolean;
begin
  if IsUninstaller() then
    Result := UninstallSilent()
  else
    Result := WizardSilent();
end;

{ Ask a running eGNnet to close (same as clicking its X), then wait for it. }
function CloseRunningApp(): Boolean;
var
  I: Integer;
begin
  Result := True;
  if AppWindow() = 0 then
    exit;
  if not IsSilent() then
    if MsgBox(CustomMessage('AppIsRunning'), mbInformation, MB_OKCANCEL) <> IDOK then
    begin
      Result := False;
      exit;
    end;
  repeat
    PostMessage(AppWindow(), WM_CLOSE, 0, 0);
    for I := 1 to 30 do
    begin
      if AppWindow() = 0 then
      begin
        WaitForAppExit();
        exit;
      end;
      Sleep(500);
    end;
    if IsSilent() then
      break;
  until MsgBox(CustomMessage('AppStillRunning'), mbError, MB_RETRYCANCEL) <> IDRETRY;
  Result := AppWindow() = 0;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  Result := '';
  if not CloseRunningApp() then
    Result := 'eGNnet is still open. Close it and run Setup again.';
end;

function InitializeUninstall(): Boolean;
begin
  Result := CloseRunningApp();
end;

function WebView2Installed(): Boolean;
var
  V: String;
  Key: String;
begin
  Key := 'SOFTWARE\Microsoft\EdgeUpdate\Clients\{#WebView2Guid}';
  Result :=
    (RegQueryStringValue(HKLM32, Key, 'pv', V) and (V <> '') and (V <> '0.0.0.0')) or
    (RegQueryStringValue(HKLM64, Key, 'pv', V) and (V <> '') and (V <> '0.0.0.0')) or
    (RegQueryStringValue(HKCU, 'Software\Microsoft\EdgeUpdate\Clients\{#WebView2Guid}', 'pv', V) and (V <> '') and (V <> '0.0.0.0'));
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  Code: Integer;
begin
  if (CurStep = ssPostInstall) and not IsSilent() and not WebView2Installed() then
    if MsgBox(CustomMessage('NoWebView2'), mbConfirmation, MB_YESNO) = IDYES then
      ShellExec('open', 'https://developer.microsoft.com/microsoft-edge/webview2/', '', '', SW_SHOWNORMAL, ewNoWait, Code);
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  DataDir: String;
begin
  if CurUninstallStep = usPostUninstall then
  begin
    DataDir := ExpandConstant('{localappdata}\{#AppName}');
    if DirExists(DataDir) and not IsSilent() then
      MsgBox(FmtMessage(CustomMessage('DataKept'), [DataDir]), mbInformation, MB_OK);
  end;
end;
