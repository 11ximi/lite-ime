; Legacy manual NSIS self-extractor (kept for emergency offline packaging).
; Release builds use `tools/ci` + lite-kit/packaging and per-user LocalAppData install.
; This script installs to Program Files and is not invoked by Makefile targets.

Unicode true
ManifestDPIAware true
SilentInstall silent
SetCompressor /SOLID lzma
SetCompressorDictSize 16

!include "x64.nsh"
!include "LogicLib.nsh"
!include "FileFunc.nsh"

!ifndef APP_VERSION
  !define APP_VERSION "0.3.15"
!endif
!ifndef DIST_DIR
  !define DIST_DIR "..\dist\windows-amd64"
!endif
!ifndef ICON_FILE
  !define ICON_FILE "..\assets\LiteIME.ico"
!endif
!ifndef OUT_FILE
  !define OUT_FILE "..\dist\release\lite-ime-setup-${APP_VERSION}-amd64.exe"
!endif

!define APP_NAME "Lite IME"
!define APP_EXE "LiteIME.exe"
!define APP_ID "io.lite-ime.desktop"
!define APP_PUBLISHER "Lite IME"
!define UNINST_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\${APP_ID}"

Name "${APP_NAME}"
Icon "${ICON_FILE}"
OutFile "${OUT_FILE}"
InstallDir "$PROGRAMFILES64\LiteIME"
RequestExecutionLevel admin
BrandingText " "

VIProductVersion "${APP_VERSION}.0"
VIAddVersionKey "ProductName" "${APP_NAME}"
VIAddVersionKey "FileDescription" "${APP_NAME} Installer"
VIAddVersionKey "FileVersion" "${APP_VERSION}"
VIAddVersionKey "ProductVersion" "${APP_VERSION}"
VIAddVersionKey "CompanyName" "${APP_PUBLISHER}"
VIAddVersionKey "LegalCopyright" "MIT / Apache-2.0 / CC-BY-4.0 (see NOTICE.md)"

Var IsSilentFlag
Var PayloadArgs
Var ExitCode

Function .onInit
  ${IfNot} ${RunningX64}
    MessageBox MB_OK|MB_ICONSTOP "${APP_NAME} requires 64-bit Windows 10 / 11."
    Abort
  ${EndIf}
  ; Preserve existing 64-bit HKLM install location (e.g. D:\LiteIME) unless /D= overrode $INSTDIR.
  SetRegView 64
  ${If} $INSTDIR == "$PROGRAMFILES64\LiteIME"
    ReadRegStr $0 HKLM "${UNINST_KEY}" "InstallLocation"
    ${If} $0 != ""
      StrCpy $INSTDIR $0
    ${EndIf}
  ${EndIf}
FunctionEnd

Section
  Call DetectSilentFlag
  InitPluginsDir
  SetOutPath "$PLUGINSDIR\payload"

  File "${DIST_DIR}\LiteIME.exe"
  File "${DIST_DIR}\lite-ime-v10.lm"
  File "${DIST_DIR}\LiteImeTSF64.dll"
  File "${DIST_DIR}\LiteImeTSF32.dll"
  File "${DIST_DIR}\LiteIME.ico"
  File "${DIST_DIR}\LICENSE"
  File "${DIST_DIR}\NOTICE.md"
  File "${DIST_DIR}\THIRD_PARTY_NOTICES.txt"
  File "${DIST_DIR}\README.md"

  StrCpy $PayloadArgs ""
  StrCmp $IsSilentFlag 1 is_silent
  Goto run_payload
is_silent:
  StrCpy $PayloadArgs "--silent"
run_payload:
  ClearErrors
  ExecWait '"$PLUGINSDIR\payload\${APP_EXE}" --setup --source "$PLUGINSDIR\payload" --dir "$INSTDIR" $PayloadArgs' $ExitCode
  IfErrors exec_failed
  Goto after_exec
exec_failed:
  StrCpy $ExitCode 1
after_exec:
  SetOutPath "$TEMP"
  RMDir /r "$PLUGINSDIR"
  SetErrorLevel $ExitCode
SectionEnd

; SilentInstall silent suppresses the shell's own UI, so detect the /S switch
; from the raw parameter list instead of relying on IfSilent.
Function DetectSilentFlag
  Push $0
  Push $1
  Push $2
  StrCpy $IsSilentFlag 0
  ${GetParameters} $0
top:
  StrCpy $1 $0 1
  StrCmp $1 " " 0 +3
  StrCpy $0 $0 "" 1
  Goto top
  StrCmp $0 "" done
  StrCpy $1 $0 1
  StrCmp $1 '"' 0 unquoted
  StrCpy $0 $0 "" 1
quoted:
  StrCpy $1 $0 1
  StrCmp $1 "" done
  StrCpy $0 $0 "" 1
  StrCmp $1 '"' 0 quoted
  Goto top
unquoted:
  StrCpy $2 ""
token:
  StrCpy $1 $0 1
  StrCmp $1 "" token_done
  StrCmp $1 " " token_done
  StrCpy $2 $2$1
  StrCpy $0 $0 "" 1
  Goto token
token_done:
  StrCmp $2 "/S" 0 top
  StrCpy $IsSilentFlag 1
done:
  Pop $2
  Pop $1
  Pop $0
FunctionEnd
