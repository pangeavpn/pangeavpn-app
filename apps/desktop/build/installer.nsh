; PangeaVPN Windows installer customizations.
;
; Assisted (branded) NSIS wizard. Adds:
;   - an Options page with a "create desktop shortcut" checkbox,
;   - a localized "what's new" link on the Finish page,
;   - registration of the privileged PangeaDaemon Windows service.
;
; electron-builder inserts customHeader AFTER its finish page is emitted, so the
; shared vars/functions and the finish-page defines live in customPageAfterChangeDir
; instead — that hook runs before MUI_PAGE_FINISH, letting electron-builder's own
; finish page (with its "run after finish" checkbox) also pick up our "what's new"
; link. Custom UI strings are localized at runtime from the active installer
; language ($LANGUAGE) rather than via LangString, so this file compiles regardless
; of insertion order. Standard wizard chrome is localized by NSIS's language files.
; Non-English strings are machine translations pending native review.

!macro customPageAfterChangeDir
  !include "nsDialogs.nsh"
  !include "LogicLib.nsh"

  Var PangeaDesktopShortcut   ; "1" = create desktop shortcut, "0" = skip
  Var PangeaChkDesktop        ; nsDialogs checkbox handle
  Var PangeaOptTitle
  Var PangeaOptSubtitle
  Var PangeaOptDesktop
  Var PangeaWhatsNew

  Function PangeaOpenReleaseNotes
    ExecShell "open" "https://github.com/pangeavpn/pangeavpn-app/releases/latest"
  FunctionEnd

  ; Populate the custom strings for the active installer language ($LANGUAGE).
  Function PangeaResolveStrings
    ${Switch} $LANGUAGE
      ${Case} 1034 ; Spanish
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

  ; Finish-page "what's new" link. Defined here (before electron-builder's
  ; MUI_PAGE_FINISH) so it is added alongside the built-in "run after finish"
  ; checkbox. Unchecked by default so it reads as an optional link.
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

!macro customInstall
  SetShellVarContext all
  CreateDirectory "$APPDATA\PangeaVPN"
  CreateDirectory "$APPDATA\PangeaVPN\bin"
  CreateDirectory "$APPDATA\PangeaVPN\bin\win"

  Var /GLOBAL PangeaLegacySettings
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

  ; NSIS leaves this directory owned by the installing user, and the daemon
  ; refuses a user-owned state dir as planted: hand it to Administrators.
  nsExec::ExecToLog 'takeown.exe /F "$APPDATA\PangeaVPN" /A'
  nsExec::ExecToLog 'icacls.exe "$APPDATA\PangeaVPN" /inheritance:r /grant:r *S-1-5-18:(OI)(CI)F *S-1-5-32-544:(OI)(CI)F'

  nsExec::ExecToLog 'sc.exe stop PangeaDaemon'
  !insertmacro PangeaWaitServiceStopped "PangeaDaemon"
  nsExec::ExecToLog 'sc.exe delete PangeaDaemon'

  CopyFiles /SILENT "$INSTDIR\resources\daemon\PangeaDaemon.exe" "$APPDATA\PangeaVPN\PangeaDaemon.exe"
  CopyFiles /SILENT "$INSTDIR\resources\daemon\wireguard.dll" "$APPDATA\PangeaVPN\wireguard.dll"
  CopyFiles /SILENT "$INSTDIR\resources\daemon\wintun.dll" "$APPDATA\PangeaVPN\wintun.dll"
  CopyFiles /SILENT "$INSTDIR\resources\bin\win\*.*" "$APPDATA\PangeaVPN\bin\win"

  nsExec::ExecToLog 'sc.exe create PangeaDaemon binPath= "\"$APPDATA\PangeaVPN\PangeaDaemon.exe\" --service" start= auto obj= LocalSystem DisplayName= "Pangea VPN Daemon"'
  nsExec::ExecToLog 'sc.exe description PangeaDaemon "Pangea VPN privileged daemon service"'
  nsExec::ExecToLog 'sc.exe failure PangeaDaemon reset= 86400 actions= restart/5000/restart/5000/restart/5000'
  nsExec::ExecToLog 'sc.exe failureflag PangeaDaemon 1'
  nsExec::ExecToLog 'powershell.exe -NoProfile -ExecutionPolicy Bypass -Command "$$ErrorActionPreference = \"Stop\"; $$serviceName = \"PangeaDaemon\"; $$ace = \"(A;;RPLOLC;;;BU)\"; $$sd = (sc.exe sdshow $$serviceName | Out-String).Trim(); if ([string]::IsNullOrWhiteSpace($$sd)) { exit 1 }; if ($$sd -notlike \"*$$ace*\") { $$sIndex = $$sd.IndexOf(\"S:\"); if ($$sIndex -ge 0) { $$sd = $$sd.Substring(0, $$sIndex) + $$ace + $$sd.Substring($$sIndex) } else { $$sd = $$sd + $$ace }; sc.exe sdset $$serviceName $$sd | Out-Null; if ($$LASTEXITCODE -ne 0) { exit $$LASTEXITCODE } }"'
  nsExec::ExecToLog 'sc.exe start PangeaDaemon'

  ; Name and icon Windows shows on our toasts; without it they are attributed
  ; to the Electron runtime instead of PangeaVPN.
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
