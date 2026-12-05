; AntroSetup.exe: the one file a person downloads to install antro. Built by build-installer.ps1
; (run by the release workflow): ISCC /DAppVersion=... /DExe=<antro.exe> /DOutDir=...
; No admin rights needed. It copies antro.exe, adds shortcuts, can start antro at sign-in, and opens
; the dashboard. antro then keeps itself up to date (it swaps antro.exe in place).
#ifndef AppVersion
  #error AppVersion is required
#endif

[Setup]
AppId={{3C5E6A12-8D47-4F0B-A9E2-77B1D04C6A21}
AppName=antro
AppVersion={#AppVersion}
AppPublisher=EntropicEquanimity
DefaultDirName={code:DefaultDir}
DisableProgramGroupPage=yes
DisableDirPage=auto
PrivilegesRequired=lowest
OutputDir={#OutDir}
OutputBaseFilename=AntroSetup
SetupIconFile=antro.ico
UninstallDisplayIcon={app}\antro.exe
UninstallDisplayName=antro
Compression=lzma2/normal
SolidCompression=yes
WizardStyle=modern
ArchitecturesInstallIn64BitMode=x64compatible
ArchitecturesAllowed=x64compatible
DirExistsWarning=no
AppendDefaultDirName=no

[Tasks]
Name: "desktopicon"; Description: "Put an antro icon on my desktop"; Flags: checkedonce
Name: "startup"; Description: "Start antro in the background when I sign in to Windows (so scheduled posts go out)"; Flags: checkedonce

[Files]
Source: "{#Exe}"; DestDir: "{app}"; DestName: "antro.exe"; Flags: ignoreversion
Source: "antro.ico"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\antro"; Filename: "{app}\antro.exe"; Parameters: "open"; WorkingDir: "{app}"; IconFilename: "{app}\antro.ico"; Comment: "Open the antro dashboard"; Flags: runminimized
Name: "{autodesktop}\antro"; Filename: "{app}\antro.exe"; Parameters: "open"; WorkingDir: "{app}"; IconFilename: "{app}\antro.ico"; Comment: "Open the antro dashboard"; Flags: runminimized; Tasks: desktopicon

[Run]
Filename: "{app}\antro.exe"; Parameters: "install --no-shortcut --no-open"; Flags: runhidden; Tasks: startup; StatusMsg: "Setting up start at sign-in..."
Filename: "{app}\antro.exe"; Parameters: "open"; Description: "Open antro now"; Flags: postinstall nowait skipifsilent runhidden

[UninstallDelete]
; antro's own updates leave these beside antro.exe. Your data (in %APPDATA%\antro) stays.
Type: files; Name: "{app}\antro.new.exe"
Type: files; Name: "{app}\antro.old.exe"
Type: files; Name: "{app}\antro.bad.exe"

[Code]
function DefaultDir(Param: String): String;
begin
  { People who ran antro from D:\antro before keep that place. }
  if FileExists('D:\antro\antro.exe') then
    Result := 'D:\antro'
  else if FileExists('D:\antro\bin\antro.exe') then
    Result := 'D:\antro\bin'
  else
    Result := ExpandConstant('{localappdata}\Programs\antro');
end;

procedure StopAntro;
var
  Code: Integer;
begin
  { A running antro keeps antro.exe locked, so ask it to quit first. }
  if FileExists(ExpandConstant('{app}\antro.exe')) then
    Exec(ExpandConstant('{app}\antro.exe'), 'stop', '', SW_HIDE, ewWaitUntilTerminated, Code);
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  StopAntro;
  Result := '';
end;

function InitializeUninstall(): Boolean;
var
  Code: Integer;
begin
  StopAntro;
  { Removes start at sign-in. }
  Exec(ExpandConstant('{app}\antro.exe'), 'uninstall', '', SW_HIDE, ewWaitUntilTerminated, Code);
  Result := True;
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if CurUninstallStep = usPostUninstall then
    SuppressibleMsgBox('antro is removed. Your accounts, videos and settings were kept in %APPDATA%\antro. ' +
      'Delete that folder yourself if you do not want them.', mbInformation, MB_OK, IDOK);
end;
