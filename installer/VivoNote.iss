; 原子笔记安装程序。用 sh build.sh installer 生成。
; 打开时先选安装方式：普通安装不需要管理员权限；管理员安装默认放在 Program Files。以后更新沿用上次的方式。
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
PrivilegesRequiredOverridesAllowed=dialog
UsedUserAreasWarning=no
MinVersion=10.0
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
CloseApplications=no
SetupMutex=VivoNoteSetup
SetupIconFile=..\winres\icon.ico
UninstallDisplayIcon={app}\VivoNote.exe
UninstallDisplayName=原子笔记
; windows11 样式会自绘弹窗，弹窗才能用上下面指定的字体；系统弹窗在英文界面的 Windows 上会把中文显示得粗细不一
WizardStyle=classic windows11
WizardSizePercent=100
WizardImageFile=side.png
WizardSmallImageFile=corner.png
Compression=lzma2/max
SolidCompression=yes
OutputDir=..\build
OutputBaseFilename=VivoNote-Setup-{#Version}

[Languages]
Name: "zh"; MessagesFile: "ChineseSimplified.isl"

[LangOptions]
DialogFontName=Microsoft YaHei UI
WelcomeFontName=Microsoft YaHei UI
WelcomeFontSize=12

[Messages]
PrivilegesRequiredOverrideTitle=选择安装方式
PrivilegesRequiredOverrideInstruction=选择安装方式
PrivilegesRequiredOverrideText2=%1可以装在你的个人文件夹，不需要管理员权限；也可以用管理员权限装到 Program Files 等受保护的位置。
PrivilegesRequiredOverrideAllUsers=管理员安装(&A)
PrivilegesRequiredOverrideCurrentUserRecommended=普通安装(&M)（推荐）
WelcomeLabel1=欢迎使用[name]安装向导
WelcomeLabel2=这个向导将引导你安装[name/ver]。%n%n如果[name]正在运行，安装时会自动保存并退出，不需要先手动关闭。
ExitSetupMessage=安装还没有完成，现在退出将不会安装原子笔记。%n%n确定要退出吗？
ClickNext=单击 [下一步(N)] 继续，或单击 [取消] 退出安装程序。
WizardSelectDir=选择安装位置
SelectDirDesc=选择[name]的安装文件夹。
SelectDirLabel3=程序将安装到下面的文件夹，笔记数据保存在其中的 data 文件夹。
SelectDirBrowseLabel=单击 [浏览(R)] 可更换位置。已有的笔记数据和登录会自动搬过去。
DiskSpaceMBLabel=至少需要 [mb] MB 可用磁盘空间。
SelectTasksDesc=选择要执行的附加任务。
SelectTasksLabel2=选择安装[name]时要执行的附加任务，然后单击 [下一步(N)]。
ReadyLabel1=安装程序已准备好安装[name]。
ReadyLabel2a=单击 [安装(I)] 开始安装。要查看或更改设置，单击 [上一步(B)]。
ReadyMemoDir=安装位置：
PreparingDesc=正在准备安装[name]。
InstallingLabel=正在安装[name]，请稍候。
FinishedHeadingLabel=[name]安装完成
FinishedLabel=[name]已安装到你的电脑，可以从开始菜单或桌面快捷方式打开。
FinishedLabelNoIcons=[name]已安装到你的电脑。
ClickFinish=单击 [完成(F)] 退出安装程序。
ConfirmUninstall=确定要卸载%1吗？
UninstallStatusLabel=正在卸载%1，请稍候。
UninstalledAll=%1已卸载。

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
Filename: "{app}\VivoNote.exe"; Description: "启动原子笔记"; Flags: nowait postinstall skipifsilent; Check: not IsAdminInstallMode
; 经资源管理器启动，程序才会以普通权限运行
Filename: "{win}\explorer.exe"; Parameters: """{app}\VivoNote.exe"""; Description: "启动原子笔记"; Flags: nowait postinstall skipifsilent; Check: IsAdminInstallMode

[Code]
const
  UninstallKey = 'Software\Microsoft\Windows\CurrentVersion\Uninstall\{{#Id}}_is1';

var
  OldDir: String;
  DeleteData: Boolean;

function DataDir: String;
begin
  if not RegQueryStringValue(HKCU, 'Software\VivoNote', 'DataDir', Result) then
    Result := '';
end;

function Within(Dir, Parent: String): Boolean;
begin
  Result := Pos(Lowercase(AddBackslash(Parent)), Lowercase(AddBackslash(Dir))) = 1;
end;

{ 卸载时保留了数据的话，重新安装默认回到原来的位置。管理员模式下，从当前用户的默认位置改到 Program Files }
function DefaultDir(Param: String): String;
begin
  Result := ExtractFileDir(DataDir);
  if (Result = '') or (CompareText(ExtractFileName(DataDir), 'data') <> 0) or
    (IsAdminInstallMode and Within(Result, ExpandConstant('{userpf}'))) then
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
  if not RegQueryStringValue(HKA, UninstallKey, 'InstallLocation', OldDir) and not RegQueryStringValue(HKCU, UninstallKey, 'InstallLocation', OldDir) then
    OldDir := '';
  OldDir := RemoveBackslashUnlessRoot(OldDir);
  Result := True;
end;

{ Inno Setup 会去掉按钮上的箭头，这里按常见安装程序的样子加回来 }
procedure CurPageChanged(Page: Integer);
begin
  WizardForm.BackButton.Caption := '< 上一步(&B)';
  if (Page <> wpReady) and (Page <> wpFinished) then
    WizardForm.NextButton.Caption := '下一步(&N) >';
end;

function HasWebView2: Boolean;
var
  V, K: String;
begin
  K := 'Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}';
  Result := (RegQueryStringValue(HKLM, 'SOFTWARE\WOW6432Node\' + K, 'pv', V) or RegQueryStringValue(HKCU, 'Software\' + K, 'pv', V))
    and (V <> '') and (V <> '0.0.0.0');
end;

{ 这些位置不能存放程序：Windows 文件夹，以及 Program Files 本身 }
function Unusable(Dir: String): Boolean;
begin
  Dir := RemoveBackslashUnlessRoot(Dir);
  Result := Within(Dir, ExpandConstant('{win}')) or (CompareText(Dir, ExpandConstant('{commonpf32}')) = 0) or
    (CompareText(Dir, ExpandConstant('{commonpf64}')) = 0);
end;

function InProgramFiles(Dir: String): Boolean;
begin
  Result := Within(Dir, ExpandConstant('{commonpf32}')) or Within(Dir, ExpandConstant('{commonpf64}'));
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
  begin
    if Unusable(WizardDirValue) then
    begin
      SuppressibleMsgBox('不能直接安装在这个系统文件夹里，请换一个位置，例如：' + #13#10#13#10 +
        ExpandConstant('{commonpf}\VivoNote'), mbError, MB_OK, IDOK);
      Result := False;
    end
    else if not IsAdminInstallMode and InProgramFiles(WizardDirValue) then
    begin
      SuppressibleMsgBox('安装到 Program Files 需要管理员权限。' + #13#10#13#10 +
        '请退出并重新打开安装程序，在开头选择 [管理员安装]。', mbError, MB_OK, IDOK);
      Result := False;
    end
    else if not Writable(WizardDirValue) then
    begin
      SuppressibleMsgBox('这个文件夹没有写入权限，请换一个位置。', mbError, MB_OK, IDOK);
      Result := False;
    end;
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

{ 清掉旧的安装：换了目录时删除旧目录里的程序文件，改成管理员模式时删除当前用户的登记和快捷方式 }
procedure CurStepChanged(Step: TSetupStep);
begin
  if (Step <> ssPostInstall) or (OldDir = '') then
    Exit;
  if CompareText(OldDir, ExpandConstant('{app}')) <> 0 then
  begin
    DeleteFile(OldDir + '\VivoNote.exe');
    DeleteFile(OldDir + '\unins000.exe');
    DeleteFile(OldDir + '\unins000.dat');
    RemoveDir(OldDir);
  end;
  if IsAdminInstallMode and RegKeyExists(HKCU, UninstallKey) then
  begin
    RegDeleteKeyIncludingSubkeys(HKCU, UninstallKey);
    DeleteFile(ExpandConstant('{userprograms}\原子笔记.lnk'));
    DeleteFile(ExpandConstant('{userdesktop}\原子笔记.lnk'));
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
