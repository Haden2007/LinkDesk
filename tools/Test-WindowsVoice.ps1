#requires -Version 7.2
# No capture or playback. -Inventory only enumerates endpoint metadata to
# verify the same paired-controller rule as the production routing policy.
param([switch]$Inventory)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$artifacts = Join-Path $root 'obj\voice-tests'
$build = @('build',"$root\LinkDesk.csproj",'-c','Release','-r','win-x64','--artifacts-path',$artifacts,'-m:1',
    '-p:OutputType=Exe','-p:DisableWinExeOutputInference=true','-p:StartupObject=LinkDesk.VoiceChecks',
    "-p:CustomAfterMicrosoftCommonTargets=$PSScriptRoot\voice\VoiceChecks.targets",'-warnaserror')
& dotnet @build
if ($LASTEXITCODE) { throw 'Voice test build failed.' }
$run = @("$artifacts\bin\LinkDesk\release_win-x64\LinkDesk.dll")
if ($Inventory) { $run += '--inventory' }
& dotnet @run
if ($LASTEXITCODE) { throw 'Voice policy checks failed.' }
