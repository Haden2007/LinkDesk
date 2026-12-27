#requires -Version 7.2
# No desktop UI, ports, session profiles, microphones or other devices.
param([string]$Stage,[string]$HostPackage)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$outDir = Join-Path $root 'obj\direct-lifecycle-checks'
& dotnet build "$root\LinkDesk.csproj" -c Release -r win-x64 --artifacts-path $outDir -m:1 -warnaserror `
    -p:OutputType=Exe -p:DisableWinExeOutputInference=true -p:StartupObject=LinkDesk.LifecycleChecks `
    "-p:CustomAfterMicrosoftCommonTargets=$PSScriptRoot\LifecycleChecks.targets" -p:NuGetAudit=false
if ($LASTEXITCODE) { throw 'Unable to build process-pipe tests.' }
& dotnet "$outDir\bin\LinkDesk\release_win-x64\LinkDesk.dll"
if ($LASTEXITCODE) { throw 'Process-pipe regression failed.' }
if ($Stage -or $HostPackage) {
    if (!$Stage -or !$HostPackage) { throw 'Specify both Stage and HostPackage.' }
    & dotnet "$outDir\bin\LinkDesk\release_win-x64\LinkDesk.dll" --validate-layout $Stage $HostPackage
    if ($LASTEXITCODE) { throw 'Staged diagnostics regression failed.' }
}
