# Compare the complete on-disk installation layout to the compressed MSI.
# This is a build-time check. No Windows Installer transaction or elevation.
param(
    [Parameter(Mandatory)][string]$Installer,
    [Parameter(Mandatory)][string]$Stage,
    [Parameter(Mandatory)][string]$HostPackage,
    [Parameter(Mandatory)][string]$Wix
)
$ErrorActionPreference = 'Stop'
$source = (Resolve-Path -LiteralPath $Stage).Path
$hostDir = (Resolve-Path -LiteralPath $HostPackage).Path
$path = (Resolve-Path -LiteralPath $Installer).Path
$tool = (Resolve-Path -LiteralPath $Wix).Path
$expected = @{}
foreach ($entry in @(
    @{Folder=(Join-Path $source 'app'); Prefix=''},
    @{Folder=(Join-Path $source 'engines'); Prefix=''},
    @{Folder=(Join-Path $source 'direct'); Prefix='direct\'},
    @{Folder=$hostDir; Prefix='host\'}
)) {
    foreach ($file in Get-ChildItem -LiteralPath $entry.Folder -Recurse -Force -File) {
        $key = $entry.Prefix + $file.FullName.Substring($entry.Folder.Length + 1)
        if ($key -eq 'host\tools\sunshinesvc.exe') { $key = 'host\tools\LinkDeskHostService.exe' }
        if ($expected.ContainsKey($key)) { throw "Duplicate installation path $key" }
        $expected[$key] = $file.FullName
    }
}
foreach ($required in @('LinkDesk.exe','stream\LinkDeskStream.exe','host\sunshine.exe','host\tools\LinkDeskHostService.exe',
        'direct\LinkDeskDirect.exe','direct\LinkDeskIroh.exe','direct\skills\linkdesk-agent\SKILL.md',
        'direct\skills\linkdesk-agent\scripts\Invoke-LinkDesk.ps1')) {
    if (!$expected.ContainsKey($required)) { throw "Required staged component not found: $required" }
}
$work = Join-Path $source ('check-payload-' + [guid]::NewGuid().ToString('N'))
[void](New-Item -ItemType Directory -Path $work)
try {
    $before = (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash
    & $tool msi decompile -x "$work\unpacked" -o "$work\index.wxs" $path *> "$work\decompile.log"
    if ($LASTEXITCODE -ne 0) {
        Get-Content -LiteralPath "$work\decompile.log" -Tail 4
        throw 'Unable to extract the LinkDesk MSI for inspection.'
    }
    $layout = [xml](Get-Content -LiteralPath "$work\index.wxs" -Raw -Encoding utf8)
    $files = $layout.SelectNodes("//*[local-name()='File']")
    foreach ($file in $files) {
        $key = $file.GetAttribute('Name')
        $parent = $file.ParentNode
        while ($parent -and $parent.LocalName -ne 'StandardDirectory') {
            if ($parent.LocalName -eq 'Directory') { $key = $parent.GetAttribute('Name') + '\' + $key }
            $parent = $parent.ParentNode
        }
        if (!$parent -or $parent.GetAttribute('Id') -ne 'ProgramFiles64Folder' -or !$key.StartsWith('LinkDesk\')) {
            throw "File outside the 64-bit LinkDesk application directory: $key"
        }
        $key = $key.Substring('LinkDesk\'.Length)
        if (!$expected.ContainsKey($key)) { throw "Unexpected or duplicate MSI file $key" }
        $id = $file.GetAttribute('Id')
        if ($id -notmatch '^[a-zA-Z_][a-zA-Z0-9_.]*$') { throw 'Unexpected MSI file id.' }
        $actual = Get-FileHash -LiteralPath "$work\unpacked\File\$id" -Algorithm SHA256
        if ($actual.Hash -ne (Get-FileHash -LiteralPath $expected[$key] -Algorithm SHA256).Hash) {
            throw "MSI payload mismatch: $key"
        }
        $expected.Remove($key)
    }
    if ($expected.Count) { throw "Missing MSI file(s): $($expected.Keys -join ', ')" }
    if ($before -ne (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash) {
        throw 'Package changed during verification.'
    }
    Write-Output "Verified $($files.Count) LinkDesk MSI file paths and SHA-256 hashes."
} finally {
    $resolved = (Resolve-Path -LiteralPath $work).Path
    if ((Split-Path -Parent $resolved) -ne $source -or
        (Split-Path -Leaf $resolved) -notmatch '^check-payload-[0-9a-f]{32}$') { throw 'Unexpected verification path.' }
    Remove-Item -LiteralPath $resolved -Recurse -Force
}
