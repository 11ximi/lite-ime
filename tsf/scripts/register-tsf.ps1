# Run in an Administrator PowerShell on Windows to register Lite IME into Win+Space.
# IMPORTANT: Copy the dist\windows-amd64 folder to a local NTFS path (e.g. C:\LiteIME)
# before registering — Windows COM/TSF & UWP AppContainer cannot load DLLs from \\wsl.localhost.
$ErrorActionPreference = "Stop"

$baseDir = $PSScriptRoot
if (-not (Test-Path (Join-Path $baseDir "LiteImeTSF64.dll"))) {
    $baseDir = Join-Path (Split-Path -Parent (Split-Path -Parent $PSScriptRoot)) "dist\windows-amd64"
}
if ($baseDir.StartsWith("\\")) {
    Write-Warning "Detected UNC path ($baseDir). Please copy this folder to a local drive (e.g. C:\LiteIME) first so Windows & UWP apps can load the TSF DLL."
}

$dll64 = Join-Path $baseDir "LiteImeTSF64.dll"
$dll32 = Join-Path $baseDir "LiteImeTSF32.dll"

if (-not (Test-Path $dll64)) {
    throw "LiteImeTSF64.dll not found in $baseDir"
}

foreach ($dll in @($dll64, $dll32)) {
    if (Test-Path $dll) {
        # Grant Read+Execute to ALL APPLICATION PACKAGES (S-1-15-2-1) and ALL RESTRICTED APPLICATION PACKAGES (S-1-15-2-2)
        # so Win10/11 SearchHost, StartMenuExperienceHost, Notepad, Terminal & UWP can load the TIP DLL.
        & icacls.exe $dll /grant "*S-1-15-2-1:(RX)" /grant "*S-1-15-2-2:(RX)" | Out-Null
    }
}

Write-Host "Registering x64 TSF DLL: $dll64"
$p64 = Start-Process -FilePath "$env:SystemRoot\System32\regsvr32.exe" -ArgumentList "/s", "`"$dll64`"" -Wait -PassThru
if ($p64.ExitCode -ne 0) { throw "regsvr32 x64 failed with exit code $($p64.ExitCode)" }

if (Test-Path $dll32) {
    Write-Host "Registering x86 (WOW64) TSF DLL: $dll32"
    $p32 = Start-Process -FilePath "$env:SystemRoot\SysWOW64\regsvr32.exe" -ArgumentList "/s", "`"$dll32`"" -Wait -PassThru
    if ($p32.ExitCode -ne 0) { throw "regsvr32 x86 failed with exit code $($p32.ExitCode)" }
}

Write-Host "Lite IME registered! Start LiteIME.exe and press Win+Space to select 'Lite IME'."
