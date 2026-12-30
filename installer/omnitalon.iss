; Omnitalon installer for Inno Setup 7, per user: no administrator rights, nothing outside the user's folders.
; Build: iscc /DVersion=1.2.3 /DSourceDir=<folder with the files> installer\omnitalon.iss  (the release workflow does it)
; There is no page for the license: it is installed beside the program.

#ifndef Version
  #define Version "0.0.0-dev"
#endif
#ifndef SourceDir
  #define SourceDir "..\dist\stage\windows"
#endif

; The program creates this mutex at start. Setup and the uninstaller refuse to go on while it exists. It is seen in one session
; only: a program of another session is found by "omnitalon stop", which reads the data folder.
#define InstanceMutex "Omnitalon.Instance"

[Setup]
; "{{" is a literal brace in Inno. The same text, with one brace, is the registry key used in [Code].
AppId={{FCA42D51-EBD5-4FFE-9674-94A2E68013E3}
AppName=Omnitalon
AppVersion={#Version}
AppPublisher=Omniatek
AppPublisherURL=https://github.com/Omniatek-fr/omnitalon
AppSupportURL=https://github.com/Omniatek-fr/omnitalon/issues
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
; {autopf} is {userpf} when Setup runs without administrator rights: %LOCALAPPDATA%\Programs.
DefaultDirName={autopf}\Omnitalon
DisableProgramGroupPage=yes
AppMutex={#InstanceMutex}
CloseApplications=no
SetupIconFile=assets\omnitalon.ico
UninstallDisplayIcon={app}\omnitalon.ico
UninstallDisplayName=Omnitalon
OutputDir=..\dist
OutputBaseFilename=omnitalon-{#Version}-setup
Compression=lzma2
SolidCompression=yes
WizardStyle=modern

[Languages]
Name: "french"; MessagesFile: "compiler:Languages\French.isl"
Name: "english"; MessagesFile: "compiler:Default.isl"

[CustomMessages]
french.DesktopIcon=Créer un raccourci sur le bureau
french.KeepModelsQuestion=Supprimer aussi les modèles téléchargés par Omnitalon ?%n%nOui : ils sont effacés.%nNon : ils restent sur le disque. Vos propres fichiers ne sont jamais touchés.
english.DesktopIcon=Create a desktop shortcut
english.KeepModelsQuestion=Also delete the models that Omnitalon downloaded?%n%nYes: they are deleted.%nNo: they stay on the disk. Your own files are never touched.

[Tasks]
Name: "desktopicon"; Description: "{cm:DesktopIcon}"; Flags: unchecked

[Files]
Source: "{#SourceDir}\omnitalon.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourceDir}\omnitalonw.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourceDir}\omnitalon.ico"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourceDir}\LICENSE"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourceDir}\THIRD_PARTY.md"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourceDir}\licenses\*"; DestDir: "{app}\licenses"; Flags: ignoreversion recursesubdirs createallsubdirs

[Icons]
Name: "{autoprograms}\Omnitalon"; Filename: "{app}\omnitalonw.exe"; IconFilename: "{app}\omnitalon.ico"
Name: "{autodesktop}\Omnitalon"; Filename: "{app}\omnitalonw.exe"; IconFilename: "{app}\omnitalon.ico"; Tasks: desktopicon

[Run]
Filename: "{app}\omnitalonw.exe"; Description: "{cm:LaunchProgram,Omnitalon}"; Flags: nowait postinstall skipifsilent

[Code]
const
  UninstallKey = 'Software\Microsoft\Windows\CurrentVersion\Uninstall\{FCA42D51-EBD5-4FFE-9674-94A2E68013E3}_is1';
  InstanceMutex = '{#InstanceMutex}';

{ Asks a running program to stop, with its own command, which ends at once when there is none. It ends the model it launched
  with it. Result ignored: if the program stays, Setup shows its own request to close it. }
procedure StopProgramIn(Dir: String);
var
  Code, I: Integer;
begin
  if (Dir <> '') and FileExists(AddBackslash(Dir) + 'omnitalon.exe') then
  begin
    Exec(AddBackslash(Dir) + 'omnitalon.exe', 'stop', Dir, SW_HIDE, ewWaitUntilTerminated, Code);
    for I := 1 to 20 do
      if CheckForMutexes(InstanceMutex) then Sleep(250);
  end;
end;

function InstalledDir(): String;
begin
  Result := '';
  if not RegQueryStringValue(HKCU, UninstallKey, 'Inno Setup: App Path', Result) then
    RegQueryStringValue(HKLM, UninstallKey, 'Inno Setup: App Path', Result);
end;

function InitializeSetup(): Boolean;
begin
  StopProgramIn(InstalledDir());
  Result := True;
end;

function InitializeUninstall(): Boolean;
begin
  StopProgramIn(ExpandConstant('{app}'));
  Result := True;
end;

{ Before the files go: the program removes what it created (its data, its engine, its shortcuts), and the models if
  the user says so. A silent uninstall keeps the models. }
procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  Choice: String;
  Code: Integer;
begin
  if CurUninstallStep = usUninstall then
  begin
    Choice := 'keep';
    if SuppressibleMsgBox(CustomMessage('KeepModelsQuestion'), mbConfirmation, MB_YESNO or MB_DEFBUTTON2, IDNO) = IDYES then
      Choice := 'delete';
    Exec(ExpandConstant('{app}\omnitalon.exe'), 'uninstall --models ' + Choice, ExpandConstant('{app}'), SW_HIDE, ewWaitUntilTerminated, Code);
  end;
end;
