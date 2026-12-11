; Shared by the installer and uninstaller: the parts of electron-builder 26's
; NSIS templates (templates/nsis/common.nsh, multiUser.nsh,
; allowOnlyOneInstallerInstance.nsh) the Electron installer used with our
; configuration (assisted, perMachine, no directory page, no menu category).
;
; Ported rather than included so the native installer does not need
; electron-builder. The behaviour, flags, mutex name, registry keys and
; process handling are kept as electron-builder had them, because an upgrade
; runs the previous version's uninstaller with exactly these flags.

!include "x64.nsh"
!include "WinVer.nsh"
!include "LogicLib.nsh"
!include "FileFunc.nsh"
!include "StdUtils.nsh"

; Command-line flags, as electron-builder's NsisScriptGenerator.flags() made
; them: ${isUpdated}, ${isForceRun}, ${isKeepShortcuts}, ${isNoDesktopShortcut},
; ${isDeleteAppData}, ${isForAllUsers}, ${isForCurrentUser}.
!macro _isUpdated _a _b _t _f
  ${StdUtils.TestParameter} $R9 "updated"
  StrCmp "$R9" "true" `${_t}` `${_f}`
!macroend
!define isUpdated `"" isUpdated ""`

!macro _isForceRun _a _b _t _f
  ${StdUtils.TestParameter} $R9 "force-run"
  StrCmp "$R9" "true" `${_t}` `${_f}`
!macroend
!define isForceRun `"" isForceRun ""`

!macro _isKeepShortcuts _a _b _t _f
  ${StdUtils.TestParameter} $R9 "keep-shortcuts"
  StrCmp "$R9" "true" `${_t}` `${_f}`
!macroend
!define isKeepShortcuts `"" isKeepShortcuts ""`

!macro _isDeleteAppData _a _b _t _f
  ${StdUtils.TestParameter} $R9 "delete-app-data"
  StrCmp "$R9" "true" `${_t}` `${_f}`
!macroend
!define isDeleteAppData `"" isDeleteAppData ""`

; electron-builder also defined no-desktop-shortcut, allusers and
; currentuser; nothing in a per-machine installer without its own desktop
; shortcut reads them, and /allusers is still accepted and ignored.

Var installMode
Var perMachineInstallationFolder
Var newStartMenuLink
Var oldStartMenuLink
Var newDesktopLink
Var oldDesktopLink
Var oldShortcutName
Var oldMenuDirectory
Var pid
Var CmdPath
Var PowerShellPath
Var IsPowerShellAvailable ; 0 = available, 1 = not available

!macro check64BitAndSetRegView
  # https://github.com/electron-userland/electron-builder/issues/2420
  ${If} ${IsWin2000}
  ${OrIf} ${IsWinME}
  ${OrIf} ${IsWinXP}
  ${OrIf} ${IsWinVista}
    MessageBox MB_OK "$(win7Required)" /SD IDOK
    Quit
  ${EndIf}

  !if "${ARCH}" == "arm64"
    ${If} ${RunningX64}
      SetRegView 64
    ${EndIf}
    ${If} ${IsNativeARM64}
      SetRegView 64
    ${EndIf}
  !else
    ${If} ${RunningX64}
      SetRegView 64
    ${Else}
      MessageBox MB_OK|MB_ICONEXCLAMATION "$(x64WinRequired)" /SD IDOK
      Quit
    ${EndIf}
  !endif
!macroend

# avoid exit code 2
!macro quitSuccess
  SetErrorLevel 0
  Quit
!macroend

!macro setLinkVars
  # old desktop shortcut (could exist or not since the user might has selected to delete it)
  ReadRegStr $oldShortcutName SHELL_CONTEXT "${INSTALL_REGISTRY_KEY}" ShortcutName
  ${if} $oldShortcutName == ""
    StrCpy $oldShortcutName "${PRODUCT_FILENAME}"
  ${endIf}
  StrCpy $oldDesktopLink "$DESKTOP\$oldShortcutName.lnk"

  # new desktop shortcut (will be created/renamed in case of a fresh installation or if the user haven't deleted the initial one)
  StrCpy $newDesktopLink "$DESKTOP\${SHORTCUT_NAME}.lnk"

  ReadRegStr $oldMenuDirectory SHELL_CONTEXT "${INSTALL_REGISTRY_KEY}" MenuDirectory
  ${if} $oldMenuDirectory == ""
    StrCpy $oldStartMenuLink "$SMPROGRAMS\$oldShortcutName.lnk"
  ${else}
    StrCpy $oldStartMenuLink "$SMPROGRAMS\$oldMenuDirectory\$oldShortcutName.lnk"
  ${endIf}

  StrCpy $newStartMenuLink "$SMPROGRAMS\${SHORTCUT_NAME}.lnk"
!macroend

# /D=<dir> handling from electron-builder's multiUser.nsh: /D must be last and
# cannot be quoted, so read the raw command line.
!macro GetDParameter outVar
  Push $R8
  Push $R9
  Push $R7
  Push $R6
  Push $R5

  ${StdUtils.GetAllParameters} $R8 "0"
  StrCpy $R9 ""
  StrLen $R7 $R8
  IntOp $R7 $R7 - 2
  StrCpy $R6 0
  ${Do}
    StrCpy $R5 $R8 3 $R6
    ${If} $R5 == "/D="
    ${OrIf} $R5 == "/d="
      IntOp $R6 $R6 + 3
      StrCpy $R9 $R8 "" $R6
      ${Break}
    ${EndIf}
    IntOp $R6 $R6 + 1
  ${LoopUntil} $R6 > $R7

  StrCpy ${outVar} $R9
  Pop $R5
  Pop $R6
  Pop $R7
  Pop $R9
  Pop $R8
!macroend

# electron-builder's setInstallModePerAllUsers. The location of an earlier
# install (Electron or native) wins, so an upgrade stays where it was: the
# Electron arm64 build put itself in "Program Files (x86)" (electron-builder
# only chose $PROGRAMFILES64 for x64 builds), and its upgrades stay there.
# A fresh install goes to $PROGRAMFILES64\PangeaVPN on both arches.
!macro setInstallModePerAllUsers
  StrCpy $installMode all
  SetShellVarContext all

  ReadRegStr $perMachineInstallationFolder HKLM "${INSTALL_REGISTRY_KEY}" InstallLocation
  ${if} $perMachineInstallationFolder != ""
    StrCpy $INSTDIR $perMachineInstallationFolder
  ${else}
    StrCpy $INSTDIR "$PROGRAMFILES64\${APP_FILENAME}"
  ${endif}

  !insertmacro GetDParameter $R0
  ${If} $R0 != ""
    StrCpy $INSTDIR $R0
  ${endif}
!macroend

# http://nsis.sourceforge.net/Allow_only_one_installer_instance
!macro ALLOW_ONLY_ONE_INSTALLER_INSTANCE
  BringToFront
  System::Call 'kernel32::CreateMutex(p 0, i1, t"${APP_GUID}")?e'
  Pop $0
  IntCmpU $0 183 0 launch launch ; ERROR_ALREADY_EXISTS
    StrLen $0 "$(^SetupCaption)"
    IntOp $0 $0 + 1 ; GetWindowText count includes \0
    StrCpy $1 "" ; Start FindWindow with NULL
    loop:
      FindWindow $1 "#32770" "" "" $1
      StrCmp 0 $1 notfound
      System::Call 'user32::GetWindowText(p r1, t.r2, ir0)'
      StrCmp $2 "$(^SetupCaption)" 0 loop
      SendMessage $1 0x112 0xF120 0 /TIMEOUT=2000 ; WM_SYSCOMMAND:SC_RESTORE
      System::Call "user32::SetForegroundWindow(p r1)"
    notfound:
      Abort
  launch:
!macroend

; --- Closing a running app (electron-builder's _CHECK_APP_RUNNING) ---------
; Both the installer and the uninstaller need it, so it is emitted once per
; side by PANGEA_APP_RUNNING_FUNCTIONS below.

; Three things here differ from electron-builder's script, each a fault in it
; that the Electron app happened not to meet:
;
; - PSModulePath is dropped first. An installer started from a PowerShell 7
;   prompt inherits its module path, where Windows PowerShell (which this
;   runs) finds PowerShell 7's modules and cannot load them: it was then
;   judged unusable, and the fallback below could not close a tray app.
;   Without the variable Windows PowerShell builds its own path.
; - A match is counted through @(...). In Windows PowerShell a single
;   CimInstance has no Count, so exactly one running process read as "not
;   running". Electron always ran several; the native app is one process,
;   and an install over it would have gone on without closing it.
; - The fallback's forced kill passes /F. It never did, so an app that
;   answers a close by hiding in the tray was never closed.
; The machine's own Windows PowerShell. This installer is a 32-bit process,
; to which $SYSDIR is the 32-bit system directory: the powershell.exe there
; is the x86 one, which Windows on Arm runs emulated. Each start of it took
; six times the native one's on an ARM64 laptop (2.5 s for 0.4 s) and 70 to
; 76 seconds on the Windows on Arm CI runner; an install starts it five
; times and the old version's uninstaller three more, which made a silent
; install 12 minutes there. Sysnative is the real System32 as a 32-bit
; process reaches it.
!macro PANGEA_POWERSHELL_PATH _VAR
  StrCpy ${_VAR} "$SYSDIR\WindowsPowerShell\v1.0\powershell.exe"
  ${if} ${FileExists} "$WINDIR\Sysnative\WindowsPowerShell\v1.0\powershell.exe"
    StrCpy ${_VAR} "$WINDIR\Sysnative\WindowsPowerShell\v1.0\powershell.exe"
  ${endIf}
!macroend

; One start of PowerShell answers both questions electron-builder asked
; with two: that Get-CimInstance is there, and that this process may run
; commands at all.
!macro IS_POWERSHELL_AVAILABLE
  System::Call 'kernel32::SetEnvironmentVariable(t "PSModulePath", p 0)'
  nsExec::Exec `"$PowerShellPath" -NoProfile -NonInteractive -C "if ((Get-Command Get-CimInstance -ErrorAction SilentlyContinue) -and ((Get-ExecutionPolicy -Scope Process) -ne 'Restricted')) { exit 0 } else { exit 1 }"`
  Pop $0
  ${if} $0 != 0
    StrCpy $0 1
  ${endIf}
  StrCpy $IsPowerShellAvailable $0
!macroend

!macro FIND_PROCESS _FILE _RETURN
  ${if} $IsPowerShellAvailable == 0
    nsExec::Exec `"$PowerShellPath" -NoProfile -NonInteractive -C "if (@(Get-CimInstance -ClassName Win32_Process | ? {$$_.Path -and $$_.Path.StartsWith('$INSTDIR', 'CurrentCultureIgnoreCase')}).Count -gt 0) { exit 0 } else { exit 1 }"`
    Pop ${_RETURN}
  ${else}
    nsExec::Exec `"$CmdPath" /C tasklist /FI "IMAGENAME eq ${_FILE}" /FO CSV /NH | "$SYSDIR\findstr.exe" /B /I /C:"\"${_FILE}\""`
    Pop ${_RETURN}
  ${endIf}
!macroend

!macro KILL_PROCESS _FILE _FORCE
  Push $0
  ${if} ${_FORCE} == 1
    ${if} $IsPowerShellAvailable == 0
      StrCpy $0 "-Force"
    ${else}
      StrCpy $0 "/F"
    ${endIf}
  ${else}
    StrCpy $0 ""
  ${endIf}

  ${if} $IsPowerShellAvailable == 0
    nsExec::Exec `"$PowerShellPath" -NoProfile -NonInteractive -C "Get-CimInstance -ClassName Win32_Process | ? {$$_.Path -and $$_.Path.StartsWith('$INSTDIR', 'CurrentCultureIgnoreCase')} | % { Stop-Process -Id $$_.ProcessId $0 }"`
  ${else}
    nsExec::Exec `taskkill $0 /IM "${_FILE}" /FI "PID ne $pid"`
  ${endIf}
  Pop $0
!macroend

!macro PANGEA_APP_RUNNING_FUNCTIONS PREFIX
  Function ${PREFIX}checkAppRunning
    StrCpy $CmdPath "$SYSDIR\cmd.exe"
    !insertmacro PANGEA_POWERSHELL_PATH $PowerShellPath
    !insertmacro IS_POWERSHELL_AVAILABLE

    ; electron-builder read its own pid and name with GetProcessInfo; the
    ; name is $EXEFILE.
    System::Call 'kernel32::GetCurrentProcessId() i .r1'
    StrCpy $pid $1
    ${if} $EXEFILE != "${APP_EXECUTABLE_FILENAME}"
      ${if} ${isUpdated}
        # allow app to exit without explicit kill
        Sleep 300
      ${endIf}

      !insertmacro FIND_PROCESS "${APP_EXECUTABLE_FILENAME}" $R0
      ${if} $R0 == 0
        ${if} ${isUpdated}
          # allow app to exit without explicit kill
          Sleep 1000
          Goto doStopProcess
        ${endIf}
        MessageBox MB_OKCANCEL|MB_ICONEXCLAMATION "$(appRunning)" /SD IDOK IDOK doStopProcess
        Quit

        doStopProcess:

        DetailPrint "$(appClosing)"

        !insertmacro KILL_PROCESS "${APP_EXECUTABLE_FILENAME}" 0
        # to ensure that files are not "in-use"
        Sleep 300

        # Retry counter
        StrCpy $R1 0

        loop:
          IntOp $R1 $R1 + 1

          !insertmacro FIND_PROCESS "${APP_EXECUTABLE_FILENAME}" $R0
          ${if} $R0 == 0
            # wait to give a chance to exit gracefully
            Sleep 1000
            !insertmacro KILL_PROCESS "${APP_EXECUTABLE_FILENAME}" 1 # 1 = force kill
            !insertmacro FIND_PROCESS "${APP_EXECUTABLE_FILENAME}" $R0
            ${if} $R0 == 0
              DetailPrint `Waiting for "${PRODUCT_NAME}" to close.`
              Sleep 2000
            ${else}
              Goto not_running
            ${endIf}
          ${else}
            Goto not_running
          ${endIf}

          # App likely running with elevated permissions.
          # Ask user to close it manually
          ${if} $R1 > 1
            MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "$(appCannotBeClosed)" /SD IDCANCEL IDRETRY loop
            Quit
          ${else}
            Goto loop
          ${endIf}
        not_running:
      ${endIf}
    ${endIf}
  FunctionEnd
!macroend

; --- Replacing files that may still be in use --------------------------------
; A silent NSIS install that cannot open a file for writing skips it, goes on
; and exits 0: an update over a file something still holds would leave two
; versions mixed together and call it a success. electron-builder met this
; with a retry loop around its archive; this does the same for File.
;
; (Whether the executable can be written is not asked beforehand: an update
; first runs the old version's uninstaller, which moves the old files out by
; renaming them, and that works on an executable still running. Asking would
; only add a way to fail.)

; Around the File commands. Silent, a file that could not be written sends
; the whole extraction round again, after closing whatever of the app came
; back, up to five times; then the install ends with exit code 2 instead of
; reporting a half-replaced app as installed. With its window up NSIS asks
; about each file itself (Abort, Retry, Ignore), and that answer stands.
!macro PANGEA_EXTRACT_BEGIN
  StrCpy $R8 0
  pangea_extract_again:
  ClearErrors
!macroend

!macro PANGEA_EXTRACT_END
  ${If} ${Errors}
  ${AndIf} ${Silent}
    IntOp $R8 $R8 + 1
    ${If} $R8 <= 5
      DetailPrint "$(appClosing)"
      !insertmacro KILL_PROCESS "${APP_EXECUTABLE_FILENAME}" 1
      Sleep 2000
      Goto pangea_extract_again
    ${EndIf}
    SetErrorLevel 2
    Quit
  ${EndIf}
  ClearErrors
!macroend
