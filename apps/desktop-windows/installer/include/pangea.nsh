; PangeaVPN installer customizations, ported from the Electron installer's
; apps/desktop/build/installer.nsh (electron-builder's customPageAfterChangeDir,
; customInit, customInstall and customUnInstall hooks). Adds:
;   - an Options page with a "create desktop shortcut" checkbox,
;   - a localized "what's new" link on the Finish page,
;   - registration of the privileged PangeaDaemon Windows service.
;
; Custom UI strings are localized at runtime from the active installer
; language ($LANGUAGE) rather than via LangString. Standard wizard chrome is
; localized by NSIS's language files. Non-English strings are machine
; translations pending native review.
;
; The service steps read the daemon from $INSTDIR\resources\daemon and the
; toast icon from $INSTDIR\resources\build, the layout electron-builder used,
; which scripts/package-windows.mjs stages unchanged.

!include "nsDialogs.nsh"
!include "LogicLib.nsh"

Var PangeaDesktopShortcut   ; "1" = create desktop shortcut, "0" = skip
Var PangeaChkDesktop        ; nsDialogs checkbox handle
Var PangeaOptTitle
Var PangeaOptSubtitle
Var PangeaOptDesktop
Var PangeaWhatsNew
Var PangeaLegacySettings

Function PangeaOpenReleaseNotes
  ExecShell "open" "https://github.com/pangeavpn/pangeavpn-app/releases/latest"
FunctionEnd

; Populate the custom strings for the active installer language ($LANGUAGE).
Function PangeaResolveStrings
  ${Switch} $LANGUAGE
    ; electron-builder loaded SpanishInternational (3082), so the Electron
    ; installer never matched its 1034 case and showed Spanish users English.
    ${Case} 3082 ; Spanish (International sort)
    ${Case} 1034 ; Spanish (Traditional sort)
      StrCpy $PangeaOptTitle "Opciones"
      StrCpy $PangeaOptSubtitle "Elija tareas adicionales"
      StrCpy $PangeaOptDesktop "Crear un acceso directo en el escritorio"
      StrCpy $PangeaWhatsNew "Ver novedades"
      ${Break}
    ${Case} 1036 ; French
      StrCpy $PangeaOptTitle "Options"
      StrCpy $PangeaOptSubtitle "Choisir des tâches supplémentaires"
      StrCpy $PangeaOptDesktop "Créer un raccourci sur le bureau"
      StrCpy $PangeaWhatsNew "Voir les nouveautés"
      ${Break}
    ${Case} 1049 ; Russian
      StrCpy $PangeaOptTitle "Параметры"
      StrCpy $PangeaOptSubtitle "Выберите дополнительные задачи"
      StrCpy $PangeaOptDesktop "Создать ярлык на рабочем столе"
      StrCpy $PangeaWhatsNew "Что нового"
      ${Break}
    ${Case} 1058 ; Ukrainian
      StrCpy $PangeaOptTitle "Параметри"
      StrCpy $PangeaOptSubtitle "Виберіть додаткові завдання"
      StrCpy $PangeaOptDesktop "Створити ярлик на робочому столі"
      StrCpy $PangeaWhatsNew "Що нового"
      ${Break}
    ${Case} 2052 ; Simplified Chinese
      StrCpy $PangeaOptTitle "选项"
      StrCpy $PangeaOptSubtitle "选择附加任务"
      StrCpy $PangeaOptDesktop "创建桌面快捷方式"
      StrCpy $PangeaWhatsNew "查看新增功能"
      ${Break}
    ${Case} 1025 ; Arabic
      StrCpy $PangeaOptTitle "خيارات"
      StrCpy $PangeaOptSubtitle "اختر مهام إضافية"
      StrCpy $PangeaOptDesktop "إنشاء اختصار على سطح المكتب"
      StrCpy $PangeaWhatsNew "عرض الجديد"
      ${Break}
    ${Default} ; English and fallback
      StrCpy $PangeaOptTitle "Options"
      StrCpy $PangeaOptSubtitle "Choose additional tasks"
      StrCpy $PangeaOptDesktop "Create a desktop shortcut"
      StrCpy $PangeaWhatsNew "View what's new"
      ${Break}
  ${EndSwitch}
FunctionEnd

; Options wizard page — a single "create desktop shortcut" checkbox.
Function PangeaOptionsPageShow
  Call PangeaResolveStrings
  !insertmacro MUI_HEADER_TEXT "$PangeaOptTitle" "$PangeaOptSubtitle"
  nsDialogs::Create 1018
  Pop $0
  ${If} $0 == error
    Abort
  ${EndIf}
  ${NSD_CreateCheckbox} 0 10u 100% 12u "$PangeaOptDesktop"
  Pop $PangeaChkDesktop
  ${If} $PangeaDesktopShortcut != "0"
    ${NSD_Check} $PangeaChkDesktop
  ${EndIf}
  nsDialogs::Show
FunctionEnd

Function PangeaOptionsPageLeave
  ${NSD_GetState} $PangeaChkDesktop $0
  ${If} $0 == 1
    StrCpy $PangeaDesktopShortcut "1"
  ${Else}
    StrCpy $PangeaDesktopShortcut "0"
  ${EndIf}
FunctionEnd

; The Options page, plus the Finish page's "what's new" link. Inserted where
; electron-builder ran customPageAfterChangeDir: before the install-files and
; finish pages, so the link sits beside the "run after finish" checkbox.
; Unchecked by default so it reads as an optional link.
!macro PangeaOptionsPage
  !define MUI_FINISHPAGE_SHOWREADME ""
  !define MUI_FINISHPAGE_SHOWREADME_NOTCHECKED
  !define MUI_FINISHPAGE_SHOWREADME_TEXT "$PangeaWhatsNew"
  !define MUI_FINISHPAGE_SHOWREADME_FUNCTION "PangeaOpenReleaseNotes"

  Page custom PangeaOptionsPageShow PangeaOptionsPageLeave
!macroend

; Default the shortcut choice to "create" so silent installs and silent
; auto-updates (which skip the Options page under /S) still get the shortcut.
!macro customInit
  StrCpy $PangeaDesktopShortcut "1"
  Call PangeaResolveStrings
!macroend

; sc.exe stop returns while the daemon is still tearing the tunnel down (up to
; tens of seconds); replacing or re-creating it before it exits fails (1072).
!ifndef PANGEA_STOP_WAIT_TICKS
  !define PANGEA_STOP_WAIT_TICKS 90 ; x 500 ms
!endif
!macro PangeaWaitServiceStopped NAME
  Push $R4
  Push $R5
  Push $R6
  Push $R7
  Push $R8
  Push $R9
  StrCpy $R9 0
  ${Do}
    System::Call 'advapi32::OpenSCManagerW(p 0, p 0, i 0x0001) p .R8'
    ${If} $R8 == 0
      ${Break}
    ${EndIf}
    System::Call 'advapi32::OpenServiceW(p R8, w "${NAME}", i 0x0004) p .R7'
    ${If} $R7 == 0
      System::Call 'advapi32::CloseServiceHandle(p R8)'
      ${Break}
    ${EndIf}
    System::Call '*(i, i, i, i, i, i, i) p .R6'
    System::Call 'advapi32::QueryServiceStatus(p R7, p R6) i .R5'
    System::Call '*$R6(i, i .R4)'
    System::Free $R6
    System::Call 'advapi32::CloseServiceHandle(p R7)'
    System::Call 'advapi32::CloseServiceHandle(p R8)'
    ${If} $R5 == 0
    ${OrIf} $R4 == 1 ; SERVICE_STOPPED
      ${Break}
    ${EndIf}
    IntOp $R9 $R9 + 1
    ${If} $R9 >= ${PANGEA_STOP_WAIT_TICKS}
      ${Break}
    ${EndIf}
    Sleep 500
  ${Loop}
  Pop $R9
  Pop $R8
  Pop $R7
  Pop $R6
  Pop $R5
  Pop $R4
!macroend

; Any user may create a directory in ProgramData, so one that SYSTEM or
; Administrators do not own may have been planted before the first install,
; with a daemon or DLL in it that nothing can overwrite and the service would
; run as SYSTEM. Such a directory (or a junction) is moved out of the way, and
; a missing one is created already locked: owned by Administrators, with no
; moment at which another user can add to it.
!macro PangeaSecureStateDir
  Push $0
  Push $1
  Push $2
  Push $3
  Push $4
  StrCpy $3 "" ; the owner of a directory that was already there
  System::Call 'kernel32::GetFileAttributesW(w "$APPDATA\PangeaVPN") i .r0'
  ${If} $0 != -1
    IntOp $1 $0 & 0x400 ; FILE_ATTRIBUTE_REPARSE_POINT
    ${If} $1 != 0
      ; Removes the junction itself, never what it points at.
      RMDir "$APPDATA\PangeaVPN"
    ${Else}
      ; SE_FILE_OBJECT, OWNER_SECURITY_INFORMATION
      System::Call 'advapi32::GetNamedSecurityInfoW(w "$APPDATA\PangeaVPN", i 1, i 1, *p .r1, p 0, p 0, p 0, *p .r2) i .r0'
      ${If} $0 == 0
        System::Call 'advapi32::ConvertSidToStringSidW(p r1, *w .r3) i .r4'
        System::Call 'kernel32::LocalFree(p r2)'
      ${EndIf}
      ${If} $3 != "S-1-5-32-544"
      ${AndIf} $3 != "S-1-5-18"
        nsExec::ExecToLog 'takeown.exe /F "$APPDATA\PangeaVPN" /A'
        nsExec::ExecToLog 'icacls.exe "$APPDATA\PangeaVPN" /reset'
        GetTempFileName $4 "$APPDATA"
        Delete $4
        Rename "$APPDATA\PangeaVPN" "$4.untrusted"
      ${EndIf}
    ${EndIf}
  ${EndIf}

  System::Call 'kernel32::GetFileAttributesW(w "$APPDATA\PangeaVPN") i .r0'
  ${If} $0 == -1
    StrCpy $1 0
    System::Call 'advapi32::ConvertStringSecurityDescriptorToSecurityDescriptorW(w "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)", i 1, *p .r1, p 0) i .r0'
    System::Call '*(i 12, p r1, i 0) p .r2' ; SECURITY_ATTRIBUTES
    ; Fails if someone made the directory again in the meantime.
    System::Call 'kernel32::CreateDirectoryW(w "$APPDATA\PangeaVPN", p r2) i .r0'
    System::Free $2
    System::Call 'kernel32::LocalFree(p r1)'
  ${Else}
    ; Still there: it is ours only if it was trusted above.
    StrCpy $0 0
    ${If} $3 == "S-1-5-32-544"
    ${OrIf} $3 == "S-1-5-18"
      StrCpy $0 1
    ${EndIf}
  ${EndIf}
  ${If} $0 == 0
    SetErrorLevel 2
    Abort "Cannot secure $APPDATA\PangeaVPN. Remove that folder and run the installer again."
  ${EndIf}
  Pop $4
  Pop $3
  Pop $2
  Pop $1
  Pop $0
!macroend

; Removes a junction itself, never what it points at.
!macro PangeaRemoveJunction PATH
  Push $0
  System::Call 'kernel32::GetFileAttributesW(w "${PATH}") i .r0'
  ${If} $0 != -1
    IntOp $0 $0 & 0x400 ; FILE_ATTRIBUTE_REPARSE_POINT
    ${If} $0 != 0
      RMDir "${PATH}"
    ${EndIf}
  ${EndIf}
  Pop $0
!macroend

!macro customInstall
  SetShellVarContext all

  StrCpy $PangeaLegacySettings "$APPDATA\PangeaVPN\settings.json"

  ; Builds before 0.7 kept the desktop's settings in the daemon's directory,
  ; which the lockdown below puts out of the app's reach. Rescue them first.
  SetShellVarContext current
  ${If} ${FileExists} "$PangeaLegacySettings"
  ${AndIfNot} ${FileExists} "$APPDATA\pangeavpn-desktop\settings.json"
    CreateDirectory "$APPDATA\pangeavpn-desktop"
    CopyFiles /SILENT "$PangeaLegacySettings" "$APPDATA\pangeavpn-desktop\settings.json"
  ${EndIf}
  SetShellVarContext all

  !insertmacro PangeaSecureStateDir
  CreateDirectory "$APPDATA\PangeaVPN\bin"
  CreateDirectory "$APPDATA\PangeaVPN\bin\win"

  ; NSIS leaves this directory owned by the installing user, and the daemon
  ; refuses a user-owned state dir as planted: hand it to Administrators.
  nsExec::ExecToLog 'takeown.exe /F "$APPDATA\PangeaVPN" /A'
  nsExec::ExecToLog 'icacls.exe "$APPDATA\PangeaVPN" /inheritance:r /grant:r *S-1-5-18:(OI)(CI)F *S-1-5-32-544:(OI)(CI)F'

  nsExec::ExecToLog 'sc.exe stop PangeaDaemon'
  !insertmacro PangeaWaitServiceStopped "PangeaDaemon"
  nsExec::ExecToLog 'sc.exe delete PangeaDaemon'

  ; An earlier installer may have locked a directory with a file planted in it,
  ; which CopyFiles cannot overwrite and reports no error for. Administrators
  ; of the directory can still delete it.
  !insertmacro PangeaRemoveJunction "$APPDATA\PangeaVPN\bin"
  CreateDirectory "$APPDATA\PangeaVPN\bin"
  !insertmacro PangeaRemoveJunction "$APPDATA\PangeaVPN\bin\win"
  CreateDirectory "$APPDATA\PangeaVPN\bin\win"
  Delete "$APPDATA\PangeaVPN\bin\win\*.*"
  Delete "$APPDATA\PangeaVPN\PangeaDaemon.exe"
  Delete "$APPDATA\PangeaVPN\wireguard.dll"
  Delete "$APPDATA\PangeaVPN\wintun.dll"

  CopyFiles /SILENT "$INSTDIR\resources\daemon\PangeaDaemon.exe" "$APPDATA\PangeaVPN\PangeaDaemon.exe"
  CopyFiles /SILENT "$INSTDIR\resources\daemon\wireguard.dll" "$APPDATA\PangeaVPN\wireguard.dll"
  CopyFiles /SILENT "$INSTDIR\resources\daemon\wintun.dll" "$APPDATA\PangeaVPN\wintun.dll"
  CopyFiles /SILENT "$INSTDIR\resources\bin\win\*.*" "$APPDATA\PangeaVPN\bin\win"

  nsExec::ExecToLog 'sc.exe create PangeaDaemon binPath= "\"$APPDATA\PangeaVPN\PangeaDaemon.exe\" --service" start= auto obj= LocalSystem DisplayName= "Pangea VPN Daemon"'
  nsExec::ExecToLog 'sc.exe description PangeaDaemon "Pangea VPN privileged daemon service"'
  nsExec::ExecToLog 'sc.exe failure PangeaDaemon reset= 86400 actions= restart/5000/restart/5000/restart/5000'
  nsExec::ExecToLog 'sc.exe failureflag PangeaDaemon 1'
  ; The machine's own PowerShell, not the emulated x86 one (base.nsh).
  !insertmacro PANGEA_POWERSHELL_PATH $PowerShellPath
  nsExec::ExecToLog '"$PowerShellPath" -NoProfile -ExecutionPolicy Bypass -Command "$$ErrorActionPreference = \"Stop\"; $$serviceName = \"PangeaDaemon\"; $$ace = \"(A;;RPLOLC;;;BU)\"; $$sd = (sc.exe sdshow $$serviceName | Out-String).Trim(); if ([string]::IsNullOrWhiteSpace($$sd)) { exit 1 }; if ($$sd -notlike \"*$$ace*\") { $$sIndex = $$sd.IndexOf(\"S:\"); if ($$sIndex -ge 0) { $$sd = $$sd.Substring(0, $$sIndex) + $$ace + $$sd.Substring($$sIndex) } else { $$sd = $$sd + $$ace }; sc.exe sdset $$serviceName $$sd | Out-Null; if ($$LASTEXITCODE -ne 0) { exit $$LASTEXITCODE } }"'
  nsExec::ExecToLog 'sc.exe start PangeaDaemon'

  ; Name and icon Windows shows on our toasts.
  WriteRegStr HKLM "Software\Classes\AppUserModelId\${APP_ID}" "DisplayName" "${PRODUCT_NAME}"
  WriteRegStr HKLM "Software\Classes\AppUserModelId\${APP_ID}" "IconUri" "$INSTDIR\resources\build\PangeaVPN.png"

  ; Optional desktop shortcut (per the Options page; created on the common
  ; desktop since this is a per-machine install). Non-fatal if it fails.
  ${If} $PangeaDesktopShortcut == "1"
    CreateShortcut "$DESKTOP\${PRODUCT_FILENAME}.lnk" "$INSTDIR\${APP_EXECUTABLE_FILENAME}" "" "$INSTDIR\${APP_EXECUTABLE_FILENAME}" 0
  ${EndIf}
!macroend

!macro customUnInstall
  SetShellVarContext all
  nsExec::ExecToLog 'sc.exe stop PangeaDaemon'
  !insertmacro PangeaWaitServiceStopped "PangeaDaemon"
  ; The daemon keeps its lock across every stop; a real uninstall must lower
  ; it, or the machine stays blocked with nothing left to unblock it.
  ${ifNot} ${isUpdated}
    ; A daemon that outlived the wait would put the lock back up right after.
    nsExec::ExecToLog 'sc.exe failure PangeaDaemon reset= 0 actions= ""'
    nsExec::ExecToLog '"$SYSDIR\taskkill.exe" /F /IM PangeaDaemon.exe'
    nsExec::ExecToLog '"$APPDATA\PangeaVPN\PangeaDaemon.exe" --clear-killswitch'
  ${endIf}
  nsExec::ExecToLog 'sc.exe delete PangeaDaemon'

  DeleteRegKey HKLM "Software\Classes\AppUserModelId\${APP_ID}"

  Delete "$DESKTOP\${PRODUCT_FILENAME}.lnk"

  Delete "$APPDATA\PangeaVPN\bin\win\*.*"
  RMDir "$APPDATA\PangeaVPN\bin\win"
  RMDir "$APPDATA\PangeaVPN\bin"
  Delete "$APPDATA\PangeaVPN\wireguard.dll"
  Delete "$APPDATA\PangeaVPN\wintun.dll"
  Delete "$APPDATA\PangeaVPN\PangeaDaemon.exe"
!macroend
