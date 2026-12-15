#requires -Version 7.2
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$Studio,
    [Parameter(Mandatory)][ValidatePattern('^[A-Za-z0-9_][A-Za-z0-9_-]{3,99}$')][string]$Usb,
    [Parameter(Mandatory)][string]$InstalledHap,
    [Parameter(Mandatory)][int]$InstalledCode,
    [string]$DiagnosticHap
)
$ErrorActionPreference = 'Stop'
$defaults = @{
    Studio=$Studio; Target=$Usb; Bundle='com.linkdesk.remote'; Hap=$InstalledHap; VersionCode=$InstalledCode
}
function Assert-Rejected([string]$Name, [hashtable]$Replace, [string]$Expected) {
    $test = $defaults.Clone()
    foreach ($key in $Replace.Keys) { $test[$key] = $Replace[$key] }
    try { & "$PSScriptRoot\Install-VerifiedHap.ps1" @test -WhatIf }
    catch {
        if ($_.Exception.Message -notmatch $Expected) { throw }
        "PASS $Name"
        return
    }
    throw "Unexpected acceptance of $Name"
}
Assert-Rejected 'wrong device' @{ExpectedDeviceHash='0'*64} 'identity changed'
Assert-Rejected 'changed file' @{ExpectedPackageHash='0'*64} 'approved package changed'
Assert-Rejected 'missing target' @{Target='OFFLINE-NO-FALLBACK'} 'not connected'
Assert-Rejected 'incorrect bundle' @{Bundle='com.linkdesk.other'} 'does not match'
Assert-Rejected 'incorrect version' @{VersionCode=$InstalledCode+1} 'does not match'
Assert-Rejected 'already installed' @{} 'equal or newer'
if ($DiagnosticHap) {
    Assert-Rejected 'fixture signed for a different device' @{
        Bundle='com.linkdesk.icediag'; Hap=$DiagnosticHap; VersionCode=1000002
    } 'not in the debug profile'
}
