param([string]$Go = 'go', [string]$Clang = 'clang')
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path "$PSScriptRoot\..\..").Path
$rs = "$root\harmonyos\entry\src\main\cpp\third_party\nanors"
$output = "$root\obj\video-lab"
New-Item -Path $output -ItemType Directory -Force | Out-Null
$previous = $env:LINKDESK_TEST_NANORS
Push-Location "$root\tools\p2p"
try {
    $env:LINKDESK_TEST_NANORS = "$output\recovery.exe"
    $libs = @()
    if ([IO.Path]::GetFileNameWithoutExtension($Clang) -match 'clang') {
        $runtime = & $Clang --print-resource-dir
        $builtins = "$runtime\lib\windows\clang_rt.builtins-x86_64.lib"
        if (Test-Path -LiteralPath $builtins) { $libs += $builtins }
    }
    & $Clang -O2 -std=c11 "-I$rs" "-I$rs\deps\obl" @libs "$PSScriptRoot\fec.c" "$rs\rs.c" `
        "$rs\deps\obl\oblas_common.c" "$rs\deps\obl\oblas_lite.c" -o $env:LINKDESK_TEST_NANORS
    if ($LASTEXITCODE) { throw 'Cannot compile nanors test' }
    & $Go test -v -count=1 -run '^Test(VideoRecovery|TimedErasures|VideoWireTiming)$' .
    if ($LASTEXITCODE) { throw 'Video recovery failed' }
} finally {
    $env:LINKDESK_TEST_NANORS = $previous
    Pop-Location
}
