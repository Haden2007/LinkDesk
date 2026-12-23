param(
    [Parameter(Mandatory)][string]$Destination
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$target = Join-Path $root 'obj\iroh-target'
$project = Join-Path $root 'tools\iroh'
Push-Location $project
try {
    & cargo build --locked --release --bin linkdesk-iroh --target-dir $target
    if ($LASTEXITCODE -ne 0) { throw 'LinkDesk iroh build failed.' }
    Copy-Item -LiteralPath (Join-Path $target 'release\linkdesk-iroh.exe') -Destination (Join-Path $Destination 'LinkDeskIroh.exe')
    $json = & cargo metadata --locked --offline --filter-platform x86_64-pc-windows-msvc --format-version 1
    if ($LASTEXITCODE -ne 0) { throw 'Could not enumerate iroh dependency licenses.' }
    $metadata = $json | ConvertFrom-Json
    $notes = [Text.StringBuilder]::new()
    foreach ($package in ($metadata.packages | Where-Object source | Sort-Object name,version)) {
        $null = $notes.AppendLine("=== $($package.name) $($package.version) | $($package.license) ===")
        $null = $notes.AppendLine("https://crates.io/crates/$($package.name)/$($package.version)")
        $folder = Split-Path -Parent $package.manifest_path
        foreach ($item in (Get-ChildItem -LiteralPath $folder -File | Where-Object Name -Match '^(LICENSE|LICENCE|COPYING|NOTICE|COPYRIGHT|UNLICENSE)([-._].*)?$')) {
            $null = $notes.AppendLine([IO.File]::ReadAllText($item.FullName))
        }
    }
    $licenses = Join-Path $Destination 'licenses'
    New-Item -ItemType Directory -Force -Path $licenses | Out-Null
    [IO.File]::WriteAllText((Join-Path $licenses 'iroh-dependencies.txt'), $notes.ToString())
} finally {
    Pop-Location
}
