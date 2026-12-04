; PangeaVPN for Windows: the installer for the native (WinUI 3) app.
;
; Reproduces the assisted, per-machine installer electron-builder 26 built for
; the Electron app (apps/desktop/package.json "build.nsis" plus
; apps/desktop/build/installer.nsh): the same pages, languages, artwork,
; install directory, registry keys, shortcut, App User Model ID, daemon
; service steps and uninstaller flags, so it upgrades an Electron install in
; place and leaves a single entry in Apps & features.
;
; Built with plain makensis by scripts/package-windows.mjs, which passes:
;   VERSION         package version, e.g. 0.8.3-rc.4
;   VERSION_WIN     its x.x.x.x form for VIProductVersion, e.g. 0.8.3.0
;   ARCH            x64 | arm64
;   APP_DIR         the staged install layout (see package-windows.mjs)
;   OUT_FILE        installer path to write
;   PLUGINS_DIR     directory holding StdUtils.dll and WinShell.dll (x86-unicode)
;   INSTALLER_ICON  installer, uninstaller and Apps & features icon (.ico)
;   HEADER_BMP      150x57 wizard header bitmap
;   SIDEBAR_BMP     164x314 welcome/finish sidebar bitmap
;   COPYRIGHT       version-info copyright line
;   ESTIMATED_SIZE  install size in KiB, for Apps & features
; and runs makensis with -INPUTCHARSET UTF8 (the includes hold translations).

!macro PANGEA_REQUIRE NAME
  !ifndef ${NAME}
    !error "${NAME} is not defined: pangeavpn.nsi is built by scripts/package-windows.mjs"
  !endif
!macroend
!insertmacro PANGEA_REQUIRE VERSION
!insertmacro PANGEA_REQUIRE VERSION_WIN
!insertmacro PANGEA_REQUIRE ARCH
!insertmacro PANGEA_REQUIRE APP_DIR
!insertmacro PANGEA_REQUIRE OUT_FILE
!insertmacro PANGEA_REQUIRE PLUGINS_DIR
!insertmacro PANGEA_REQUIRE INSTALLER_ICON
!insertmacro PANGEA_REQUIRE HEADER_BMP
!insertmacro PANGEA_REQUIRE SIDEBAR_BMP
!insertmacro PANGEA_REQUIRE COPYRIGHT
!insertmacro PANGEA_REQUIRE ESTIMATED_SIZE
!if "${ARCH}" != "x64"
  !if "${ARCH}" != "arm64"
    !error "ARCH must be x64 or arm64, not ${ARCH}"
  !endif
!endif

Unicode true
!addincludedir "include"
!addplugindir /x86-unicode "${PLUGINS_DIR}"

; --- Identity. electron-builder derived these from apps/desktop/package.json;
; an upgrade only finds the Electron install if they stay exactly the same. ---
!define APP_ID "com.pangea.pangeavpn"
; UUID v5 of APP_ID in electron-builder's namespace
; (50e065bc-3134-11e6-9bab-38c9862bdaf3): its default nsis.guid.
!define APP_GUID "92b4d900-57fb-59ac-85d9-40e18489914a"
!define UNINSTALL_APP_KEY "${APP_GUID}"
!define PRODUCT_NAME "PangeaVPN"
!define PRODUCT_FILENAME "PangeaVPN"
!define APP_FILENAME "PangeaVPN"
!define SHORTCUT_NAME "PangeaVPN"
!define COMPANY_NAME "Pangea"
; package.json has no description; electron-builder still wrote Comments "".
!define APP_DESCRIPTION ""
!define HOMEPAGE "https://pangeavpn.org"
; electron-builder removed these with --delete-app-data: Electron's userData
; folders (productFilename, and the package name with its slash as a backslash).
!define APP_PACKAGE_NAME "@pangeavpn\desktop"
!define UNINSTALL_DISPLAY_NAME "${PRODUCT_NAME} ${VERSION}"
!define APP_EXECUTABLE_FILENAME "${PRODUCT_FILENAME}.exe"
!define UNINSTALL_FILENAME "Uninstall ${PRODUCT_FILENAME}.exe"
!define INSTALL_REGISTRY_KEY "Software\${APP_GUID}"
!define UNINSTALL_REGISTRY_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\${UNINSTALL_APP_KEY}"

; --- General (electron-builder's common.nsh and its makensis commands) ---
Name "${PRODUCT_NAME}" "${PRODUCT_NAME}"
BrandingText "${PRODUCT_NAME} ${VERSION}"
OutFile "${OUT_FILE}"
RequestExecutionLevel admin
ShowInstDetails nevershow
ShowUninstDetails nevershow
FileBufSize 64
; electron-builder stored a 7z app package and unpacked it with its Nsis7z
; plugin; plain makensis compresses the files itself.
SetCompressor /SOLID lzma

VIProductVersion "${VERSION_WIN}"
VIAddVersionKey /LANG=1033 ProductName "${PRODUCT_NAME}"
VIAddVersionKey /LANG=1033 ProductVersion "${VERSION}"
VIAddVersionKey /LANG=1033 LegalCopyright "${COPYRIGHT}"
VIAddVersionKey /LANG=1033 FileDescription "${APP_DESCRIPTION}"
VIAddVersionKey /LANG=1033 FileVersion "${VERSION}"
VIAddVersionKey /LANG=1033 CompanyName "${COMPANY_NAME}"

; --- Modern UI ---
!define MUI_ICON "${INSTALLER_ICON}"
!define MUI_UNICON "${INSTALLER_ICON}"
!define MUI_HEADERIMAGE
!define MUI_HEADERIMAGE_RIGHT
!define MUI_HEADERIMAGE_BITMAP "${HEADER_BMP}"
!define MUI_WELCOMEFINISHPAGE_BITMAP "${SIDEBAR_BMP}"
!define MUI_UNWELCOMEFINISHPAGE_BITMAP "${SIDEBAR_BMP}"

!include "base.nsh"
!include "MUI2.nsh"
!include "messages.nsh"
!include "pangea.nsh"
!include "electron.nsh"

Var appExe
Var launchLink
Var keepShortcuts
Var startAppArgs

; --- Installer pages (electron-builder's assistedInstaller.nsh, perMachine:
; no install-mode page, no directory page, no license page) ---
!insertmacro PangeaOptionsPage
!insertmacro MUI_PAGE_INSTFILES

Function StartApp
  ${if} ${isUpdated}
    StrCpy $1 "--updated"
  ${else}
    StrCpy $1 ""
  ${endif}
  ${StdUtils.ExecShellAsUser} $0 "$launchLink" "open" "$1"
FunctionEnd
!define MUI_FINISHPAGE_RUN
!define MUI_FINISHPAGE_RUN_FUNCTION "StartApp"
!insertmacro MUI_PAGE_FINISH

; --- Uninstaller pages ---
!insertmacro MUI_UNPAGE_WELCOME
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_UNPAGE_FINISH

; nsis.installerLanguages, in electron-builder's order (the first is the
; fallback); the wizard follows the Windows display language.
!insertmacro MUI_LANGUAGE "English"
!insertmacro MUI_LANGUAGE "SpanishInternational"
!insertmacro MUI_LANGUAGE "French"
!insertmacro MUI_LANGUAGE "Russian"
!insertmacro MUI_LANGUAGE "Ukrainian"
!insertmacro MUI_LANGUAGE "SimpChinese"
!insertmacro MUI_LANGUAGE "Arabic"

!insertmacro PANGEA_APP_RUNNING_FUNCTIONS ""
!insertmacro PANGEA_APP_RUNNING_FUNCTIONS "un."

Function .onInit
  !insertmacro check64BitAndSetRegView
  !insertmacro ALLOW_ONLY_ONE_INSTALLER_INSTANCE
  !insertmacro setInstallModePerAllUsers
  !insertmacro customInit
FunctionEnd

!include "install.nsh"
!include "uninstall.nsh"
