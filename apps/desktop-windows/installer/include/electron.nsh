; Upgrading over an Electron-era install.
;
; The Electron installer registered itself under the same keys this one uses
; (see pangeavpn.nsi), so uninstallOldVersion runs its uninstaller exactly as
; an Electron-to-Electron upgrade did: silently, with --updated, which stops
; and deletes the PangeaDaemon service without lowering the kill switch,
; removes its daemon copies from %ProgramData%\PangeaVPN, deletes its uninstall
; and install keys, and moves the whole install directory away. Nothing it
; touches is user data: settings and state live in %APPDATA%\pangeavpn-desktop,
; %APPDATA%\@pangeavpn\desktop and %ProgramData%\PangeaVPN (token, logs,
; config), which it leaves alone without --delete-app-data.
;
; PangeaRemoveElectronFiles is the fallback for when that uninstaller is gone
; or failed to launch: it deletes the Electron runtime (the files electron-
; builder 26 / Electron 45 shipped) from $INSTDIR before the native files are
; written, so no Chromium or Node file survives an upgrade. It only names
; Electron's own files, never a directory the native app also uses.

!macro PangeaRemoveElectronFiles
  ${If} ${FileExists} "$INSTDIR\resources\app.asar"
  ${OrIf} ${FileExists} "$INSTDIR\resources.pak"
  ${OrIf} ${FileExists} "$INSTDIR\locales\*.pak"
    DetailPrint "Removing the Electron runtime from $INSTDIR"
    ; Electron's app bundle and electron-builder's helpers.
    Delete "$INSTDIR\resources\app.asar"
    RMDir /r "$INSTDIR\resources\app.asar.unpacked"
    RMDir /r "$INSTDIR\resources\app"
    Delete "$INSTDIR\resources\app-update.yml"
    Delete "$INSTDIR\resources\elevate.exe"
    ; Chromium and Node, as Electron lays them out beside the exe.
    Delete "$INSTDIR\chrome_100_percent.pak"
    Delete "$INSTDIR\chrome_200_percent.pak"
    Delete "$INSTDIR\resources.pak"
    Delete "$INSTDIR\icudtl.dat"
    Delete "$INSTDIR\snapshot_blob.bin"
    Delete "$INSTDIR\v8_context_snapshot.bin"
    Delete "$INSTDIR\natives_blob.bin"
    Delete "$INSTDIR\d3dcompiler_47.dll"
    Delete "$INSTDIR\dxcompiler.dll"
    Delete "$INSTDIR\dxil.dll"
    Delete "$INSTDIR\electron_wer.dll"
    Delete "$INSTDIR\ffmpeg.dll"
    Delete "$INSTDIR\libEGL.dll"
    Delete "$INSTDIR\libGLESv2.dll"
    Delete "$INSTDIR\vk_swiftshader.dll"
    Delete "$INSTDIR\vk_swiftshader_icd.json"
    Delete "$INSTDIR\vulkan-1.dll"
    Delete "$INSTDIR\LICENSE.electron.txt"
    Delete "$INSTDIR\LICENSES.chromium.html"
    RMDir /r "$INSTDIR\locales"
    RMDir /r "$INSTDIR\swiftshader"
    ; The Electron PangeaVPN.exe, its uninstaller and uninstallerIcon.ico are
    ; replaced by the native files of the same names.
  ${EndIf}
!macroend
