param([Parameter(Mandatory)][string]$Directory)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path -LiteralPath $Directory).Path
$qt = $null
# Read PE headers and version resources only. Do not invoke any installed code.
function Test-LinkDeskRuntimeFile([string]$Name, $QtVersion) {
    $path = Join-Path $root $Name
    if (!(Test-Path -LiteralPath $path -PathType Leaf)) { return $false }
    if (!$Name.EndsWith('.dll')) { return (Get-Item -LiteralPath $path).Length -gt 0 }
    $reader = [IO.BinaryReader]::new([IO.File]::OpenRead($path))
    try {
        $file = $reader.BaseStream
        if ($file.Length -lt 64 -or $reader.ReadUInt16() -ne 0x5A4D) { return $false }
        $file.Position = 60
        $pe = $reader.ReadUInt32()
        if ($pe -lt 64 -or $pe -gt $file.Length - 24) { return $false }
        $file.Position = $pe
        if ($reader.ReadUInt32() -ne 0x4550 -or $reader.ReadUInt16() -ne 0x8664) { return $false }
        $count = $reader.ReadUInt16()
        $file.Position = $pe + 20
        $sections = $pe + 24 + $reader.ReadUInt16()
        if (($reader.ReadUInt16() -band 0x2000) -eq 0 -or $count -lt 1 -or
            $sections + 40 * $count -gt $file.Length) { return $false }
        for ($i = 0; $i -lt $count; $i++) {
            $file.Position = $sections + 40 * $i + 16
            $length = [long]$reader.ReadUInt32()
            $start = $reader.ReadUInt32()
            if ($length -gt 0 -and $length + $start -gt $file.Length) { return $false }
        }
    } finally {
        $reader.Dispose()
    }
    $version = [Diagnostics.FileVersionInfo]::GetVersionInfo($path)
    if ($Name -eq 'Qt6Core.dll') { return $version.ProductMajorPart -eq 6 }
    if ($Name -match '^(Qt6|platforms\\|tls\\)') {
        return $version.ProductMajorPart -eq $QtVersion.ProductMajorPart -and $version.ProductMinorPart -eq $QtVersion.ProductMinorPart
    }
    if ($Name -match '^SDL([23])') { return $version.ProductMajorPart -eq [int]$Matches[1] }
    return $true
}

$entries = @(Get-Content -LiteralPath (Join-Path $PSScriptRoot 'StreamingRuntime.txt') | Where-Object { $_ })
if ($entries[0] -ne 'Qt6Core.dll') { throw 'Invalid LinkDesk runtime manifest.' }
foreach ($entry in $entries) {
    $valid = $false
    foreach ($alternative in $entry.Split('|')) {
        if (Test-LinkDeskRuntimeFile $alternative $qt) { $valid = $true; break }
    }
    if (!$valid) { throw "Missing or incompatible LinkDesk streaming file: $entry" }
    if ($entry -eq 'Qt6Core.dll') { $qt = (Get-Item -LiteralPath (Join-Path $root $entry)).VersionInfo }
}
Write-Output $qt.ProductVersion
