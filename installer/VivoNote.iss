; 原子笔记安装程序。用 sh build.sh installer 生成。
; 笔记数据放在安装目录的 data 文件夹；退出程序、搬迁数据、清理注册表由 VivoNote.exe setup 完成（internal/setup）。
#define Exe "..\build\VivoNote.exe"
#define Version GetStringFileInfo(Exe, "ProductVersion")
#define Id "8B1F6E0C-5C0B-4E57-9B0F-6A2D3C7E41A5"

[Setup]
AppId={{{#Id}}
AppName=原子笔记
AppVersion={#Version}
AppVerName=原子笔记 {#Version}
AppPublisher=VivoNote（非官方）
VersionInfoVersion={#Version}
VersionInfoDescription=原子笔记桌面版（非官方）安装程序
DefaultDirName={code:DefaultDir}
DisableDirPage=no
DisableWelcomePage=no
DisableProgramGroupPage=yes
AllowNetworkDrive=no
AllowUNCPath=no
PrivilegesRequired=lowest
MinVersion=10.0
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
CloseApplications=no
SetupMutex=VivoNoteSetup
SetupIconFile=..\winres\icon.ico
UninstallDisplayIcon={app}\VivoNote.exe
UninstallDisplayName=原子笔记
WizardStyle=modern dynamic
WizardSmallImageFile=..\winres\icon.png
Compression=lzma2/max
SolidCompression=yes
OutputDir=..\build
OutputBaseFilename=VivoNote-Setup-{#Version}

[Languages]
Name: "zh"; MessagesFile: "ChineseSimplified.isl"

[LangOptions]
DialogFontName=Microsoft YaHei UI
WelcomeFontName=Microsoft YaHei UI

[Messages]
SelectDirLabel3=程序将安装到下列文件夹，笔记数据保存在其中的 data 文件夹。
SelectDirBrowseLabel=点“下一步”继续；要换位置，请点“浏览”。已有的笔记数据和登录会自动搬过去。

[Tasks]
Name: "desktop"; Description: "创建桌面快捷方式"

[Dirs]
Name: "{app}"; Flags: uninsalwaysuninstall

[Files]
Source: "{#Exe}"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\原子笔记"; Filename: "{app}\VivoNote.exe"; WorkingDir: "{app}"
Name: "{autodesktop}\原子笔记"; Filename: "{app}\VivoNote.exe"; WorkingDir: "{app}"; Tasks: desktop

[Run]
Filename: "{app}\VivoNote.exe"; Description: "启动原子笔记"; Flags: nowait postinstall skipifsilent

[Code]
var
  OldDir: String;
  DeleteData: Boolean;

function DataDir: String;
begin
  if not RegQueryStringValue(HKCU, 'Software\VivoNote', 'DataDir', Result) then
    Result := '';
end;

{ 卸载时保留了数据的话，重新安装默认回到原来的位置 }
function DefaultDir(Param: String): String;
begin
  Result := ExtractFileDir(DataDir);
  if (Result = '') or (CompareText(ExtractFileName(DataDir), 'data') <> 0) then
    Result := ExpandConstant('{autopf}\VivoNote');
end;

{ 运行辅助命令，成功返回空串，否则返回原因 }
function Helper(Exe, Cmd, Dir: String): String;
var
  Code: Integer;
  Msg: String;
  Lines: TArrayOfString;
  I: Integer;
begin
  Result := '';
  Msg := ExpandConstant('{tmp}\setup-error.txt');
  DeleteFile(Msg);
  if not Exec(Exe, 'setup ' + Cmd + ' "' + Msg + '" "' + Dir + '"', '', SW_HIDE, ewWaitUntilTerminated, Code) then
    Result := SysErrorMessage(Code)
  else if Code <> 0 then
  begin
    if LoadStringsFromFile(Msg, Lines) then
      for I := 0 to GetArrayLength(Lines) - 1 do
        Result := Result + Lines[I] + #13#10;
    if Result = '' then
      Result := '操作没有完成（代码 ' + IntToStr(Code) + '）';
  end;
  if Result <> '' then
    Log('setup ' + Cmd + ': ' + Result);
end;

function InitializeSetup: Boolean;
begin
  if not RegQueryStringValue(HKCU, 'Software\Microsoft\Windows\CurrentVersion\Uninstall\{{#Id}}_is1', 'InstallLocation', OldDir) then
    OldDir := '';
  OldDir := RemoveBackslashUnlessRoot(OldDir);
  Result := True;
end;

function HasWebView2: Boolean;
var
  V, K: String;
begin
  K := 'Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}';
  Result := (RegQueryStringValue(HKLM, 'SOFTWARE\WOW6432Node\' + K, 'pv', V) or RegQueryStringValue(HKCU, 'Software\' + K, 'pv', V))
    and (V <> '') and (V <> '0.0.0.0');
end;

{ 系统文件夹需要管理员权限，以后普通权限下无法更新 }
function InSystemDir(Dir: String): Boolean;
begin
  Dir := Lowercase(AddBackslash(Dir));
  Result := (Pos(Lowercase(AddBackslash(ExpandConstant('{commonpf32}'))), Dir) = 1) or
    (Pos(Lowercase(AddBackslash(ExpandConstant('{commonpf64}'))), Dir) = 1) or (Pos(Lowercase(AddBackslash(ExpandConstant('{win}'))), Dir) = 1);
end;

function Writable(Dir: String): Boolean;
var
  F: String;
  Made: Boolean;
begin
  Made := not DirExists(Dir);
  F := Dir + '\.write-test';
  Result := ForceDirectories(Dir) and SaveStringToFile(F, 'x', False);
  DeleteFile(F);
  if Made then
    RemoveDir(Dir);
end;

function NextButtonClick(Page: Integer): Boolean;
var
  Code: Integer;
begin
  Result := True;
  if Page = wpWelcome then
  begin
    if not HasWebView2 and (SuppressibleMsgBox('这台电脑缺少微软 WebView2 组件，原子笔记需要它才能显示界面。' + #13#10#13#10 +
      '是否打开微软下载页面？也可以先继续安装，之后再装这个组件。', mbConfirmation, MB_YESNO, IDNO) = IDYES) then
      ShellExec('open', 'https://developer.microsoft.com/zh-cn/microsoft-edge/webview2/', '', '', SW_SHOW, ewNoWait, Code);
  end
  else if Page = wpSelectDir then
    if InSystemDir(WizardDirValue) or not Writable(WizardDirValue) then
    begin
      SuppressibleMsgBox('这个文件夹不能用，请换一个位置。' + #13#10#13#10 +
        '笔记数据也保存在安装目录里，所以不能选 Program Files 等系统文件夹，或没有写入权限的位置。', mbError, MB_OK, IDOK);
      Result := False;
    end;
end;

function UpdateReadyMemo(Space, NewLine, UserInfo, Dir, SetupType, Components, Group, Tasks: String): String;
begin
  Result := Dir + NewLine + NewLine + '笔记数据位置：' + NewLine + Space + WizardDirValue + '\data';
  if Tasks <> '' then
    Result := Result + NewLine + NewLine + Tasks;
end;

{ 在复制程序文件之前搬数据：失败时安装中止，原来的程序和数据都不变 }
function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  ExtractTemporaryFile('VivoNote.exe');
  Result := Helper(ExpandConstant('{tmp}\VivoNote.exe'), 'prepare', ExpandConstant('{app}'));
end;

{ 换了安装目录时，清掉旧目录里的程序文件 }
procedure CurStepChanged(Step: TSetupStep);
begin
  if (Step = ssPostInstall) and (OldDir <> '') and (CompareText(OldDir, ExpandConstant('{app}')) <> 0) then
  begin
    DeleteFile(OldDir + '\VivoNote.exe');
    DeleteFile(OldDir + '\unins000.exe');
    DeleteFile(OldDir + '\unins000.dat');
    RemoveDir(OldDir);
  end;
end;

{ 在用户确认卸载之后执行；Abort 会中止卸载 }
procedure BeforeUninstall;
var
  Msg: String;
begin
  if FileExists(ExpandConstant('{app}\VivoNote.exe')) then
  begin
    Msg := Helper(ExpandConstant('{app}\VivoNote.exe'), 'quit', ExpandConstant('{app}'));
    if Msg <> '' then
    begin
      SuppressibleMsgBox(Msg, mbError, MB_OK, IDOK);
      Abort;
    end;
  end;
  DeleteData := DirExists(ExpandConstant('{app}\data')) and
    (SuppressibleTaskDialogMsgBox('要保留这台电脑上的笔记数据吗？',
      '保留：data 文件夹和登录信息留在原处，以后重新安装可以接着用。' + #13#10 +
      '删除：已同步到 vivo 云端的笔记不受影响，但还没同步的改动会丢失。',
      mbConfirmation, MB_YESNO, ['保留数据', '删除数据'], 0, IDYES) = IDNO);
end;

procedure CurUninstallStepChanged(Step: TUninstallStep);
var
  Msg, Cmd: String;
begin
  if Step = usAppMutexCheck then
    BeforeUninstall
  else if Step = usUninstall then
  begin
    Cmd := 'clean';
    if DeleteData then
      Cmd := 'purge';
    Msg := Helper(ExpandConstant('{app}\VivoNote.exe'), Cmd, ExpandConstant('{app}'));
    if (Msg <> '') and DeleteData then
      SuppressibleMsgBox('笔记数据没有删干净：' + #13#10 + Msg, mbError, MB_OK, IDOK);
  end;
end;
