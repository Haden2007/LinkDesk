# Offline, uses only copies in a new directory. No DLLs are executed.
param([Parameter(Mandatory)][string]$RuntimeDirectory)
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$source = (Resolve-Path -LiteralPath $RuntimeDirectory).Path
$validate = Join-Path $root 'installer\Assert-StreamingRuntime.ps1'
$manifest = Get-Content -LiteralPath (Join-Path $root 'installer\StreamingRuntime.txt') | Where-Object { $_ }
$labRoot = [IO.Path]::GetFullPath((Join-Path $root 'obj'))
$lab = Join-Path $labRoot ('runtime-test-' + [guid]::NewGuid().ToString('N'))
[void](New-Item -ItemType Directory -Path $lab)
function Assert-LinkDeskRuntimeFailure([string]$Expected) {
    try { & $validate -Directory $lab | Out-Null }
    catch {
        if ($_.Exception.Message -eq "Missing or incompatible LinkDesk streaming file: $Expected") { return }
        throw
    }
    throw "Did not detect missing or mismatched runtime component: $Expected"
}
function Get-LinkDeskFixturePath([string]$Name) {
    $file = [IO.Path]::GetFullPath((Join-Path $lab $Name))
    if (!$file.StartsWith($lab + '\', [StringComparison]::OrdinalIgnoreCase)) { throw 'Unexpected test file name' }
    return $file
}
try {
    $expectedVersion = & $validate -Directory $source
    $files = @{}
    foreach ($entry in $manifest) {
        $selected = $entry.Split('|') | Where-Object {Test-Path -LiteralPath (Join-Path $source $_) -PathType Leaf} | Select-Object -First 1
        if (!$selected) { throw "Missing fixture $entry" }
        $dest = Get-LinkDeskFixturePath $selected
        [void][IO.Directory]::CreateDirectory((Split-Path -Parent $dest))
        Copy-Item -LiteralPath (Join-Path $source $selected) -Destination $dest
        $files[$entry] = $dest
    }
    if ((& $validate -Directory $lab) -ne $expectedVersion) {throw 'Runtime version mismatch'}
    foreach ($entry in $manifest) {
        $file = $files[$entry]
        $held = Get-LinkDeskFixturePath 'paused.tmp'
        [IO.File]::Move($file, $held)
        try { Assert-LinkDeskRuntimeFailure $entry }
        finally { [IO.File]::Move($held, $file) }
    }
    foreach ($entry in @('SDL3.dll', 'platforms\qwindows.dll', 'Qt6QuickControls2.dll')) {
        Copy-Item -LiteralPath $files['SDL2.dll'] -Destination $files[$entry] -Force
        Assert-LinkDeskRuntimeFailure $entry
        Copy-Item -LiteralPath (Join-Path $source $entry) -Destination $files[$entry] -Force
    }
    $truncated = 'SDL3.dll'
    $handle = [IO.File]::OpenWrite($files[$truncated])
    try { $handle.SetLength(4096) } finally { $handle.Dispose() }
    Assert-LinkDeskRuntimeFailure $truncated
    Copy-Item -LiteralPath (Join-Path $source $truncated) -Destination $files[$truncated] -Force
    [IO.File]::WriteAllText($files['Qt6Gui.dll'],'not a library')
    Assert-LinkDeskRuntimeFailure 'Qt6Gui.dll'
    Copy-Item -LiteralPath (Join-Path $source 'Qt6Gui.dll') -Destination $files['Qt6Gui.dll'] -Force
    $tls = $manifest | Where-Object {$_ -like 'tls\*'} | Select-Object -First 1
    $other = Get-LinkDeskFixturePath ($tls.Split('|') | Where-Object { (Get-LinkDeskFixturePath $_) -ne $files[$tls] } | Select-Object -First 1)
    Copy-Item -LiteralPath $files[$tls] -Destination $other
    [IO.File]::WriteAllBytes($files[$tls], [byte[]]@())
    if ((& $validate -Directory $lab) -ne $expectedVersion) {throw 'TLS fallback did not work'}
    Write-Output "PASS LinkDesk streaming runtime $expectedVersion. Checked $($manifest.Count) missing groups, wrong Qt and SDL, truncated files and TLS fallback."
} finally {
    $resolved = (Resolve-Path -LiteralPath $lab).Path
    if ((Split-Path -Parent $resolved) -ne $labRoot -or
        (Split-Path -Leaf $resolved) -notmatch '^runtime-test-[0-9a-f]{32}$') { throw 'Unsafe test cleanup path' }
    Remove-Item -LiteralPath $resolved -Recurse -Force
}
