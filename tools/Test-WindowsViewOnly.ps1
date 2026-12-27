param(
    [Parameter(Mandatory)][string]$ClientSource,
    [Parameter(Mandatory)][string]$ClientBuild,
    [string]$Compiler = 'cl.exe',
    [string]$RuntimeDirectory
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$source = (Resolve-Path -LiteralPath $ClientSource).Path
$build = (Resolve-Path -LiteralPath $ClientBuild).Path
$lib = Join-Path $source 'libs\windows\lib\x64'
$include = Join-Path $source 'libs\windows\include'
$common = Join-Path $source 'moonlight-common-c\moonlight-common-c'
$static = (Resolve-Path -LiteralPath "$build\moonlight-common-c\release\moonlight-common-c.lib").Path
$streamer = (Resolve-Path -LiteralPath "$build\app\release\LinkDeskStream.exe").Path
$tests = Join-Path $PSScriptRoot 'view-only'
$dest = (New-Item -ItemType Directory -Path (Join-Path $root ('obj\watch-' + [guid]::NewGuid().ToString('N')))).FullName
$previousPath = $env:Path
Push-Location $dest
try {
    $compilerArgs = @('/MD','/nologo','/std:c11','/DNDEBUG','/DHAS_QOS_FLOWID=1','/DHAS_PQOS_FLOWID=1',
        '/DHAS_SOCKLEN_T','/DWIN32','/DWIN64',"/I$common\src","/I$common\enet\include","/I$include",
        "/I$include\x64","$tests\TestInput.c",'/link',"/LIBPATH:$lib",$static,'ws2_32.lib','winmm.lib',
        'user32.lib','gdi32.lib','libcrypto.lib','libssl.lib')
    & $Compiler @compilerArgs
    if ($LASTEXITCODE) { throw 'Viewer input test failed to build.' }
    $env:Path = "$lib;$previousPath"
    & "$dest\TestInput.exe"
    if ($LASTEXITCODE) { throw 'Native viewer input test failed.' }
    $env:Path = $previousPath
    $buildArgs = @('build',"$root\LinkDesk.csproj",'-c','Release','-r','win-x64','--artifacts-path',"$dest\managed",
        '-p:OutputType=Exe','-p:DisableWinExeOutputInference=true','-p:StartupObject=LinkDesk.LaunchChecks',
        "-p:CustomAfterMicrosoftCommonTargets=$tests\LaunchChecks.targets",'-warnaserror')
    & dotnet @buildArgs
    if ($LASTEXITCODE) { throw 'Viewer launch checks failed to build.' }
    $legacy = "$dest\legacy.bin"
    [IO.File]::WriteAllText($legacy, 'Legacy linkdesk_direct streamer without the viewer capability')
    & dotnet "$dest\managed\bin\LinkDesk\release_win-x64\LinkDesk.dll" $streamer $legacy $RuntimeDirectory
    if ($LASTEXITCODE) { throw 'Viewer launch checks failed.' }
} finally {
    $env:Path = $previousPath
    Pop-Location
}
