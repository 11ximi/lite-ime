# Build both x64 and x86 zero-dependency TSF TIP DLLs on Windows using MSVC + CMake.
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$outDir = Join-Path (Split-Path -Parent $root) "dist\windows-amd64"
New-Item -ItemType Directory -Force -Path $outDir | Out-Null

Write-Host "=== Building LiteImeTSF64.dll (x64) ==="
cmake -S $root -B "$root\build-x64" -A x64
cmake --build "$root\build-x64" --config Release
Copy-Item "$root\build-x64\Release\LiteImeTSF64.dll" "$outDir\LiteImeTSF64.dll" -Force

Write-Host "=== Building LiteImeTSF32.dll (x86 WOW64) ==="
cmake -S $root -B "$root\build-x86" -A Win32
cmake --build "$root\build-x86" --config Release
Copy-Item "$root\build-x86\Release\LiteImeTSF32.dll" "$outDir\LiteImeTSF32.dll" -Force

Write-Host "Done! Artifacts placed in $outDir"
Get-ChildItem "$outDir\LiteImeTSF*.dll"
