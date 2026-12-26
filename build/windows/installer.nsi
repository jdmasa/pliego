; Pliego installer (docs/desktop.md, "Installer"). Per-user: no administrator rights needed.
;
;   makensis /DVERSION=0.1.0 /DEXE=..\..\bin\pliego-desktop.exe /DOUT=..\..\dist build\windows\installer.nsi
;
; Installs Pliego.exe (the desktop window build) to %LOCALAPPDATA%\Programs\Pliego, adds Start-menu and
; desktop shortcuts and an entry in Settings > Apps. Uninstalling never touches the books (the projects
; folder) or the user library (%AppData%\pliego).

Unicode true
SetCompressor /SOLID lzma

!ifndef VERSION
  !define VERSION "0.0.0"
!endif
!ifndef EXE
  !define EXE "..\..\bin\pliego-desktop.exe"
!endif
!ifndef OUT
  !define OUT "..\..\dist"
!endif

!define APP "Pliego"
!define UNINST_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\Pliego"
!define MUTEX "Local\Pliego-Desktop-Window"
!define WEBVIEW2_GUID "{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}"
!define WEBVIEW2_URL "https://go.microsoft.com/fwlink/p/?LinkId=2124703"

Name "${APP}"
OutFile "${OUT}\Pliego-Setup-${VERSION}.exe"
InstallDir "$LOCALAPPDATA\Programs\Pliego"
InstallDirRegKey HKCU "${UNINST_KEY}" "InstallLocation"
RequestExecutionLevel user
BrandingText "Pliego ${VERSION}"

VIProductVersion "${VERSION}.0"
VIAddVersionKey /LANG=0 "ProductName" "Pliego"
VIAddVersionKey /LANG=0 "FileDescription" "Pliego installer"
VIAddVersionKey /LANG=0 "FileVersion" "${VERSION}"
VIAddVersionKey /LANG=0 "ProductVersion" "${VERSION}"
VIAddVersionKey /LANG=0 "LegalCopyright" "Licensed under GPL-3.0"

!include "MUI2.nsh"

!define MUI_ICON "icon.ico"
!define MUI_UNICON "icon.ico"
!define MUI_ABORTWARNING
!define MUI_FINISHPAGE_RUN "$INSTDIR\Pliego.exe"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

; The system language picks one of these (else English).
!insertmacro MUI_LANGUAGE "English"
!insertmacro MUI_LANGUAGE "Catalan"
!insertmacro MUI_LANGUAGE "Spanish"

LangString RUNNING ${LANG_ENGLISH} "Pliego is open. Close its window (your changes are saved when you do), then click Retry."
LangString RUNNING ${LANG_CATALAN} "Pliego és obert. Tanca'n la finestra (els canvis es desen en tancar-la) i fes clic a Torna-ho a provar."
LangString RUNNING ${LANG_SPANISH} "Pliego está abierto. Cierra su ventana (los cambios se guardan al cerrarla) y haz clic en Reintentar."
LangString WEBVIEW ${LANG_ENGLISH} "Pliego needs the Microsoft Edge WebView2 Runtime, which is missing on this computer. Open the download page now?"
LangString WEBVIEW ${LANG_CATALAN} "Pliego necessita el Microsoft Edge WebView2 Runtime, que no és en aquest ordinador. Vols obrir ara la pàgina de baixada?"
LangString WEBVIEW ${LANG_SPANISH} "Pliego necesita Microsoft Edge WebView2 Runtime, que no está en este equipo. ¿Abrir ahora la página de descarga?"
LangString SEC_APP ${LANG_ENGLISH} "Pliego (required)"
LangString SEC_APP ${LANG_CATALAN} "Pliego (obligatori)"
LangString SEC_APP ${LANG_SPANISH} "Pliego (obligatorio)"
LangString SEC_DESKTOP ${LANG_ENGLISH} "Desktop shortcut"
LangString SEC_DESKTOP ${LANG_CATALAN} "Drecera a l'escriptori"
LangString SEC_DESKTOP ${LANG_SPANISH} "Acceso directo en el escritorio"
LangString UN_KEPT ${LANG_ENGLISH} "Your photobooks and saved layouts were not removed."
LangString UN_KEPT ${LANG_CATALAN} "Els teus fotollibres i les maquetes desades no s'han esborrat."
LangString UN_KEPT ${LANG_SPANISH} "Tus fotolibros y las maquetas guardadas no se han borrado."

; Wait until the Pliego window is closed (its single-instance mutex is gone).
!macro WaitClosed L
  ${L}:
    System::Call 'kernel32::OpenMutexW(i 0x00100000, i 0, w "${MUTEX}") p .r0'
    ${If} $0 P<> 0
      System::Call 'kernel32::CloseHandle(p r0)'
      MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "$(RUNNING)" /SD IDCANCEL IDRETRY ${L}
      Abort
    ${EndIf}
!macroend

!include "LogicLib.nsh"

Function .onInit
  !insertmacro WaitClosed retry_in
FunctionEnd

Section "$(SEC_APP)" SecApp
  SectionIn RO
  SetOutPath "$INSTDIR"
  File "/oname=Pliego.exe" "${EXE}"
  File "/oname=LICENSE.txt" "..\..\LICENSE"
  WriteUninstaller "$INSTDIR\Uninstall.exe"

  CreateShortCut "$SMPROGRAMS\Pliego.lnk" "$INSTDIR\Pliego.exe" "" "$INSTDIR\Pliego.exe" 0

  WriteRegStr HKCU "${UNINST_KEY}" "DisplayName" "Pliego"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayIcon" "$INSTDIR\Pliego.exe"
  WriteRegStr HKCU "${UNINST_KEY}" "Publisher" "Pliego"
  WriteRegStr HKCU "${UNINST_KEY}" "URLInfoAbout" "https://github.com/jdmasa/pliego"
  WriteRegStr HKCU "${UNINST_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINST_KEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKCU "${UNINST_KEY}" "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoRepair" 1
  SectionGetSize ${SecApp} $0
  WriteRegDWORD HKCU "${UNINST_KEY}" "EstimatedSize" $0

  ; WebView2 is part of Windows 10/11; offer the download page if it is missing.
  ReadRegStr $0 HKLM "SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\${WEBVIEW2_GUID}" "pv"
  ${If} $0 == ""
    ReadRegStr $0 HKLM "SOFTWARE\Microsoft\EdgeUpdate\Clients\${WEBVIEW2_GUID}" "pv"
  ${EndIf}
  ${If} $0 == ""
    ReadRegStr $0 HKCU "Software\Microsoft\EdgeUpdate\Clients\${WEBVIEW2_GUID}" "pv"
  ${EndIf}
  ${If} $0 == ""
  ${OrIf} $0 == "0.0.0.0"
    IfSilent +3
    MessageBox MB_YESNO|MB_ICONEXCLAMATION "$(WEBVIEW)" IDNO +2
    ExecShell "open" "${WEBVIEW2_URL}"
  ${EndIf}
SectionEnd

Section "$(SEC_DESKTOP)" SecDesktop
  CreateShortCut "$DESKTOP\Pliego.lnk" "$INSTDIR\Pliego.exe" "" "$INSTDIR\Pliego.exe" 0
SectionEnd

Function un.onInit
  !insertmacro WaitClosed retry_un
FunctionEnd

Section "Uninstall"
  Delete "$INSTDIR\Pliego.exe"
  Delete "$INSTDIR\LICENSE.txt"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
  Delete "$SMPROGRAMS\Pliego.lnk"
  Delete "$DESKTOP\Pliego.lnk"
  DeleteRegKey HKCU "${UNINST_KEY}"
  DetailPrint "$(UN_KEPT)"
SectionEnd
