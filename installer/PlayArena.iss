; Optional Inno Setup 6 script if compiling with ISCC.exe
#define MyAppName "PlayArena"
#define MyAppVersion "1.0.0"
#define MyAppPublisher "PlayArena Software"
#define MyAppExeName "PlayArena.exe"

[Setup]
AppId={{7D52B91E-428C-4605-9E15-994F6C02A9A1}
AppName={#MyAppName}
AppVersion={#MyAppVersion}
AppPublisher={#MyAppPublisher}
DefaultDirName={localappdata}\Programs\{#MyAppName}
DefaultGroupName={#MyAppName}
PrivilegesRequired=lowest
OutputDir=..\dist
OutputBaseFilename=PlayArena-InnoSetup
SetupIconFile=assets\playarena.ico
UninstallDisplayIcon={app}\playarena.ico
Compression=lzma2
SolidCompression=yes
WizardStyle=modern

[Files]
Source: "..\dist\payload\PlayArena.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\payload\playarena-cli.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "assets\playarena.ico"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\README.md"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{group}\PlayArena Desktop"; Filename: "{app}\{#MyAppExeName}"; Parameters: "-desktop"; IconFilename: "{app}\playarena.ico"
Name: "{group}\PlayArena LAN & Mobile Server"; Filename: "{app}\playarena-cli.exe"; IconFilename: "{app}\playarena.ico"
Name: "{group}\Uninstall PlayArena"; Filename: "{uninstallexe}"
Name: "{userdesktop}\PlayArena"; Filename: "{app}\{#MyAppExeName}"; Parameters: "-desktop"; IconFilename: "{app}\playarena.ico"

[Run]
Filename: "{app}\{#MyAppExeName}"; Parameters: "-desktop"; Description: "Launch PlayArena Desktop"; Flags: nowait postinstall skipifsilent
