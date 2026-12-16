param(
    [Parameter(Mandatory)][string]$HostSource,
    [Parameter(Mandatory)][string]$Ffmpeg,
    [string]$Compiler = 'g++'
)
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path "$PSScriptRoot\..\..").Path
$output = "$root\obj\video-lab"
New-Item -Path $output -ItemType Directory -Force | Out-Null
if (!(Test-Path "$HostSource\src\linkdesk_rate.h")) { throw 'Apply windows-host-adaptive-rate.patch first.' }
& $Compiler -O2 -std=c++23 -iquote "$HostSource\src" "$PSScriptRoot\test-rate.cpp" -o "$output\test-rate.exe"
if ($LASTEXITCODE) { throw 'Controller test failed to build' }
& "$output\test-rate.exe"
if ($LASTEXITCODE) { throw 'Controller test failed' }
& $Compiler -O2 -std=c++20 -iquote "$HostSource\src" "$PSScriptRoot\qsv-rate.cpp" "-I$Ffmpeg\include" "-L$Ffmpeg\lib" `
    '-Wl,--start-group' -lavcodec -lswscale -lavutil -lcbs -lSvtAv1Enc -lx264 -lx265 -lhdr10plus -lvpl '-Wl,--end-group' `
    -lmfplat -lole32 -lstrmiids -lmfuuid -lz -lbcrypt -lws2_32 -lshlwapi -lwinmm -ld3d11 -ldxgi -lsetupapi -o "$output\qsv-rate.exe"
if ($LASTEXITCODE) { throw 'Quick Sync test failed to build' }
& "$output\qsv-rate.exe" --feedback
if ($LASTEXITCODE) { throw "Quick Sync feedback test failed ($LASTEXITCODE)" }
