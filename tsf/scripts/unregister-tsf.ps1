# Run in an Administrator PowerShell on Windows to cleanly unregister Lite IME.
$ErrorActionPreference = "Stop"

$baseDir = $PSScriptRoot
if (-not (Test-Path (Join-Path $baseDir "LiteImeTSF64.dll"))) {
    $baseDir = Join-Path (Split-Path -Parent (Split-Path -Parent $PSScriptRoot)) "dist\windows-amd64"
}

$dll64 = Join-Path $baseDir "LiteImeTSF64.dll"
$dll32 = Join-Path $baseDir "LiteImeTSF32.dll"

if (Test-Path $dll64) {
    Start-Process -FilePath "$env:SystemRoot\System32\regsvr32.exe" -ArgumentList "/s", "/u", "`"$dll64`"" -Wait | Out-Null
}
if (Test-Path $dll32) {
    Start-Process -FilePath "$env:SystemRoot\SysWOW64\regsvr32.exe" -ArgumentList "/s", "/u", "`"$dll32`"" -Wait | Out-Null
}
Write-Host "Lite IME unregistered."
