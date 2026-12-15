param([string]$Wix = 'wix')

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$version = ([xml](Get-Content -LiteralPath (Join-Path $root 'LinkDesk.csproj') -Raw)).Project.PropertyGroup.Version
$work = Join-Path $root 'obj\installer'
$dist = Join-Path $root 'dist'
New-Item -ItemType Directory -Force -Path $work, $dist | Out-Null

function Get-VerifiedPackage([string]$Name, [string]$Url, [string]$Sha256) {
    $destination = Join-Path $work $Name
    if (-not (Test-Path -LiteralPath $destination) -or (Get-FileHash -LiteralPath $destination).Hash -ne $Sha256) {
        $partial = "$destination.part"
        Invoke-WebRequest -Uri $Url -OutFile $partial
        if ((Get-FileHash -LiteralPath $partial).Hash -ne $Sha256) {
            Remove-Item -LiteralPath $partial
            throw "SHA-256 verification failed for $Name."
        }
        Move-Item -LiteralPath $partial -Destination $destination -Force
    }
    return $destination
}

$moonlight = Get-VerifiedPackage 'MoonlightSetup-6.2.0.exe' `
    'https://github.com/moonlight-stream/moonlight-qt/releases/download/v6.2.0/MoonlightSetup-6.2.0.exe' `
    'ee2a1b56ec83010f4f8a275bb71892a7dc7a3bc874dfaebe706b74d5d10831bd'
$sunshine = Get-VerifiedPackage 'Sunshine-Windows-AMD64-installer.msi' `
    'https://github.com/SunshineStream/Sunshine/releases/download/v2026.914.233613/Sunshine-Windows-AMD64-installer.msi' `
    '1d7fed8beecd5889dc7ff14cf9f42d6d38f37c3066c13c6c2a5f4e91847e0ccf'

$app = Join-Path $dist 'win-x64'
dotnet publish (Join-Path $root 'LinkDesk.csproj') -c Release -r win-x64 --self-contained true `
    -p:PublishSingleFile=true -p:IncludeNativeLibrariesForSelfExtract=true -p:DebugType=None -warnaserror -o $app
if ($LASTEXITCODE -ne 0) { throw 'LinkDesk publish failed.' }

$msi = Join-Path $work 'LinkDesk.msi'
& $Wix build (Join-Path $PSScriptRoot 'LinkDesk.wxs') -arch x64 -d "AppVersion=$version" `
    -d "AppExe=$(Join-Path $app 'LinkDesk.exe')" -o $msi
if ($LASTEXITCODE -ne 0) { throw 'LinkDesk MSI build failed.' }
& (Join-Path $PSScriptRoot 'Assert-MsiVersion.ps1') -Installer $msi -ExpectedVersion $version

& $Wix build (Join-Path $PSScriptRoot 'Bundle.wxs') -arch x64 -ext WixToolset.BootstrapperApplications.wixext -ext WixToolset.Util.wixext `
    -d "AppVersion=$version" `
    -d "LinkDeskMsi=$msi" -d "MoonlightExe=$moonlight" -d "SunshineMsi=$sunshine" -d "IconFile=$(Join-Path $root 'Assets\LinkDesk.ico')" `
    -o (Join-Path $dist 'LinkDesk-Setup-x64.exe')
if ($LASTEXITCODE -ne 0) { throw 'LinkDesk installer build failed.' }
