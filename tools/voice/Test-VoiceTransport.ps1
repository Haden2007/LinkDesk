#requires -Version 7.2
# Two local controllers, two staged Go helpers and memory-only PCM.
# Requires a global IPv6 address. Never falls back to external IPv4 STUN.
param(
    [Parameter(Mandatory)][string]$Helper,
    [ValidateRange(1, 10)][int]$Repeat = 1,
    [switch]$BuildOnly
)
$ErrorActionPreference = 'Stop'
if (!$IsWindows) { throw 'The desktop transport check requires Windows.' }
$binary = (Resolve-Path -LiteralPath $Helper).Path
if ((Split-Path -Leaf $binary) -ne 'LinkDeskDirect.exe' -or !(Test-Path -LiteralPath $binary -PathType Leaf)) {
    throw 'Provide a staged LinkDeskDirect.exe.'
}
$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$artifacts = Join-Path $root 'obj\voice-transport-tests'
$build = @('build', "$root\LinkDesk.csproj", '-c', 'Release', '-r', 'win-x64', '--artifacts-path', $artifacts,
    '-m:1', '-warnaserror', '-p:NuGetAudit=false', '-p:OutputType=Exe', '-p:DisableWinExeOutputInference=true',
    '-p:StartupObject=LinkDesk.VoiceTransport', "-p:CustomAfterMicrosoftCommonTargets=$PSScriptRoot\VoiceTransport.targets")
& dotnet @build
if ($LASTEXITCODE) { throw 'Voice transport harness build failed.' }
if ($BuildOnly) { return }
for ($i = 1; $i -le $Repeat; $i++) {
    & dotnet "$artifacts\bin\LinkDesk\release_win-x64\LinkDesk.dll" $binary
    if ($LASTEXITCODE) { throw "Voice transport failed in round $i." }
}
