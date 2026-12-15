#requires -Version 7.2
param(
    [Parameter(Mandatory)][string]$Studio,
    [Parameter(Mandatory)][string]$OutputDirectory,
    [ValidatePattern('^127\.0\.0\.1:[0-9]{1,5}$')][string]$Emulator = '127.0.0.1:5555'
)
$ErrorActionPreference = 'Stop'
$hdc = "$Studio\sdk\default\openharmony\toolchains\hdc.exe"
$install = Join-Path $PSScriptRoot 'Install-VerifiedHap.ps1'
$defaults = @{
    Studio = $Studio
    Target = $Emulator
    Bundle = 'com.linkdesk.icediag'
    Hap = "$OutputDirectory\LinkDeskLab-2.hap"
    VersionCode = 1000002
}
function Assert-LabFixture {
    $model = & $hdc -t $Emulator shell param get const.product.model
    if ("$model".Trim() -cne 'emulator') { throw 'Only an emulator is supported.' }
    $dump = (& $hdc -t $Emulator shell bm dump -n com.linkdesk.icediag) -join "`n"
    if ($dump -notmatch '(?m)^    "versionCode": 1000002,') { throw 'Expected the signed 1.0.2 test fixture.' }
}
function Assert-Blocked([string]$Name, [hashtable]$Changes, [string]$Expected) {
    $case = $defaults.Clone()
    foreach ($key in $Changes.Keys) { $case[$key] = $Changes[$key] }
    try { & $install @case -WhatIf }
    catch {
        if ($_.Exception.Message -notmatch $Expected) { throw }
        Write-Output "PASS $Name"
        return
    }
    throw "Unexpected acceptance: $Name"
}
Assert-LabFixture
Assert-Blocked 'no device fallback' @{Target='OFFLINE-LAB-NOT-A-DEVICE'} 'not connected'
Assert-Blocked 'wrong bundle' @{Bundle='com.linkdesk.wrong'} 'does not match'
Assert-Blocked 'wrong version' @{VersionCode=1000033} 'does not match'
Assert-Blocked 'repeat' @{} 'equal or newer'
Assert-Blocked 'downgrade' @{Hap="$OutputDirectory\LinkDeskLab-1.hap";VersionCode=1000001} 'equal or newer'
$bad = Join-Path $OutputDirectory ('unsigned-test-' + [guid]::NewGuid().ToString('N') + '.hap')
try {
    $archive = [IO.Compression.ZipFile]::Open($bad,'Create')
    try {
        $writer = [IO.StreamWriter]::new($archive.CreateEntry('module.json').Open())
        try { $writer.Write('{"app":{"bundleName":"com.linkdesk.icediag","versionCode":1000003,"versionName":"1.0.3"}}') }
        finally { $writer.Dispose() }
    } finally { $archive.Dispose() }
    Assert-Blocked 'unsigned' @{Hap=$bad;VersionCode=1000003} 'Local SDK command failed|Signature verification did not succeed'
} finally { if (Test-Path -LiteralPath $bad) { Remove-Item -LiteralPath $bad } }
Assert-LabFixture
