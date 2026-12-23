param(
    [Parameter(Mandatory)][string]$Go,
    [Parameter(Mandatory)][string]$Wix,
    [Parameter(Mandatory)][string]$EnginePackage,
    [Parameter(Mandatory)][string]$PatchedStreamer,
    [Parameter(Mandatory)][string]$HostPackage
)

$ErrorActionPreference = 'Stop'
$Go = (Resolve-Path -LiteralPath $Go).Path
$Wix = (Resolve-Path -LiteralPath $Wix).Path
$EnginePackage = (Resolve-Path -LiteralPath $EnginePackage).Path
$PatchedStreamer = (Resolve-Path -LiteralPath $PatchedStreamer).Path
$HostPackage = (Resolve-Path -LiteralPath $HostPackage).Path
# Legacy packages use the same executable name and product version.
foreach ($engine in @((Join-Path $HostPackage 'sunshine.exe'), $PatchedStreamer)) {
    $image = [Text.Encoding]::ASCII.GetString([IO.File]::ReadAllBytes($engine))
    if (!$image.Contains('linkdesk_direct')) {
        throw "The selected engine lacks support for LinkDesk invitation pairing: $engine"
    }
}
$image = $null
$root = Split-Path -Parent $PSScriptRoot
$version = ([xml](Get-Content -LiteralPath (Join-Path $root 'LinkDesk.csproj') -Raw)).Project.PropertyGroup.Version
$stage = Join-Path $root ('obj\installer\direct-' + [guid]::NewGuid().ToString('N'))
$app = Join-Path $stage 'app'
$direct = Join-Path $stage 'direct'
$engines = Join-Path $stage 'engines'
New-Item -ItemType Directory -Path $app, $direct, $engines -Force | Out-Null
Copy-Item -LiteralPath (Join-Path $EnginePackage 'stream'), (Join-Path $EnginePackage 'relay') -Destination $engines -Recurse
Copy-Item -LiteralPath $PatchedStreamer -Destination (Join-Path $engines 'stream\LinkDeskStream.exe') -Force

Push-Location (Join-Path $root 'tools\p2p')
try {
    & $Go build -trimpath -o (Join-Path $direct 'LinkDeskDirect.exe') .
    if ($LASTEXITCODE -ne 0) { throw 'LinkDesk Direct build failed.' }
    $licenses = Join-Path $direct 'licenses'
    New-Item -ItemType Directory -Path $licenses | Out-Null
    $goRoot = & $Go env GOROOT
    Copy-Item -LiteralPath (Join-Path $goRoot 'LICENSE') -Destination (Join-Path $licenses 'Go-LICENSE.txt')
    $modules = & $Go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}|{{.Dir}}{{end}}{{end}}' .
    if ($LASTEXITCODE -ne 0) { throw 'LinkDesk Direct dependency discovery failed.' }
    foreach ($module in ($modules | Where-Object { $_ } | Sort-Object -Unique)) {
        $name, $directory = $module -split '\|', 2
        $prefix = $name -replace '[^A-Za-z0-9.-]', '_'
        Get-ChildItem -LiteralPath $directory -File |
            Where-Object Name -Match '^(LICENSE|COPYING|NOTICE|PATENTS)(\.|$)' |
            ForEach-Object { Copy-Item -LiteralPath $_.FullName -Destination (Join-Path $licenses "$prefix-$($_.Name).txt") }
    }
} finally {
    Pop-Location
}

& (Join-Path $PSScriptRoot 'Build-Iroh.ps1') -Destination $direct
$skillPath = Join-Path $direct 'skills\linkdesk-agent'
New-Item -ItemType Directory -Path "$skillPath\agents","$skillPath\scripts" -Force | Out-Null
foreach ($part in 'SKILL.md','agents\openai.yaml','scripts\Invoke-LinkDesk.ps1') {
    Copy-Item -LiteralPath "$root\.agents\skills\linkdesk-agent\$part" -Destination "$skillPath\$part"
}

dotnet publish (Join-Path $root 'LinkDesk.csproj') -c Release -r win-x64 --self-contained true `
    -p:PublishSingleFile=true -p:IncludeNativeLibrariesForSelfExtract=true -p:DebugType=None -warnaserror -o $app
if ($LASTEXITCODE -ne 0) { throw 'LinkDesk publish failed.' }

$output = Join-Path $root "dist\LinkDesk-Windows-$version-ipv4-preview.msi"
& $Wix build (Join-Path $PSScriptRoot 'LinkDesk.wxs') -arch x64 -ext WixToolset.Firewall.wixext `
    -d "AppVersion=$version" `
    -d "AppExe=$(Join-Path $app 'LinkDesk.exe')" -d "DirectDir=$direct" `
    -d "RelayPreviewDir=$engines" -d "RelayHostDir=$HostPackage" -o $output
if ($LASTEXITCODE -ne 0) { throw 'LinkDesk MSI build failed.' }
& (Join-Path $PSScriptRoot 'Assert-MsiVersion.ps1') -Installer $output -ExpectedVersion $version
Get-Item -LiteralPath $output
