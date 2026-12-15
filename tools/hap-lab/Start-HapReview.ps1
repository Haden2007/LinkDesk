#requires -Version 7.2
<#
One signed package on one already connected HDC target. The review
connection does not transport HDC. Use a private terminal for the invitation.
#>
[CmdletBinding(SupportsShouldProcess)]
param(
    [Parameter(Mandatory)][string]$Studio,
    [Parameter(Mandatory)][string]$Target,
    [Parameter(Mandatory)][string]$Bundle,
    [Parameter(Mandatory)][string]$Hap,
    [Parameter(Mandatory)][int]$VersionCode,
    [Parameter(Mandatory)][string]$Direct,
    [ValidatePattern('\A[0-9a-fA-F]{64}\z')][string]$ExpectedDeviceHash
)
$ErrorActionPreference='Stop'
$hdc=(Resolve-Path -LiteralPath "$Studio\sdk\default\openharmony\toolchains\hdc.exe").Path
$directPath=(Resolve-Path -LiteralPath $Direct).Path
if ([IO.Path]::GetFileName($directPath) -ine 'LinkDeskDirect.exe') { throw 'Select the LinkDesk direct helper.' }
$installer="$PSScriptRoot\Install-VerifiedHap.ps1"
if ($Target -cmatch '\A127\.0\.0\.1:([0-9]{1,5})\z') {
    $port=[int]$Matches[1]
    if (!$ExpectedDeviceHash -or $port -lt 1024 -or $port -gt 65535) {
        throw 'A loopback device requires an independently verified USB device hash.'
    }
} elseif ($Target -cmatch '\A[a-zA-Z0-9_][a-zA-Z0-9_-]{3,99}\z' -and
    ((& $hdc list targets -v) -match ('^'+[regex]::Escape($Target)+'\s+USB\s+Connected\s+'))) {
    $id=[regex]::Matches((& $hdc -t $Target shell bm get -u) -join ' ', '(?i)\b[0-9a-f]{64}\b')
    if ($id.Count -ne 1) { throw 'Cannot verify target.' }
    $pin=[Convert]::ToHexString([Security.Cryptography.SHA256]::HashData([Convert]::FromHexString($id[0].Value)))
    if ($ExpectedDeviceHash -and $pin -ine $ExpectedDeviceHash) { throw 'USB identity mismatch.' }
    $ExpectedDeviceHash=$pin
} else {
    throw 'Select an already authorized USB or pinned loopback device.'
}
$argsForInstall=@{
    Studio=$Studio;Target=$Target;Bundle=$Bundle;Hap=(Resolve-Path -LiteralPath $Hap).Path;VersionCode=$VersionCode
    ExpectedDeviceHash=$ExpectedDeviceHash
    ExpectedPackageHash=(Get-FileHash -LiteralPath $Hap).Hash
}
& $installer @argsForInstall -WhatIf
if (!$PSCmdlet.ShouldProcess("$Bundle ($VersionCode)",'Request approval for one signed HAP on the selected tablet')) { return }
function New-LabProcess([string]$Path,[string[]]$Arguments) {
    $info=[Diagnostics.ProcessStartInfo]::new($Path)
    $info.UseShellExecute=$false
    $info.CreateNoWindow=$true
    $info.RedirectStandardInput=$true
    $info.RedirectStandardOutput=$true
    $info.RedirectStandardError=$true
    $null=$info.Environment.Remove('LINKDESK_SIGNAL_URL')
    foreach ($item in $Arguments) { $info.ArgumentList.Add($item) }
    $p=[Diagnostics.Process]::Start($info)
    $null=$p.StandardError.ReadToEndAsync()
    return $p
}
function Close-LabProcess($p) {
    if (!$p) { return }
    try {
        if (!$p.HasExited) {
            $p.StandardInput.Close()
            if (!$p.WaitForExit(300)) { $p.Kill($true); $p.WaitForExit() }
        }
    } finally { $p.Dispose() }
}
$helper=$null
$sdk=$null
try {
    $helper=New-LabProcess $directPath @('hap-review')
    $manifest=@{Bundle=$Bundle;Version=$VersionCode;Digest=$argsForInstall.ExpectedPackageHash}
    $helper.StandardInput.WriteLine(($manifest|ConvertTo-Json -Compress))
    $clock=[Diagnostics.Stopwatch]::StartNew()
    $read=$helper.StandardOutput.ReadLineAsync()
    while ($clock.Elapsed.TotalSeconds -lt 90) {
        if ($read.Wait(60)) {
            $line=$read.GetAwaiter().GetResult()
            if (!$line) { throw 'Review session ended. Check the actual installed version.' }
            $evt=ConvertFrom-Json -InputObject $line
            switch ($evt.State) {
                'offer' {
                    if ($evt.Value -cnotmatch '^LD4-O-[a-zA-Z0-9_.-]+$') { throw 'Unexpected review invitation.' }
                    Write-Host "$Bundle ($VersionCode) SHA-256 $($argsForInstall.ExpectedPackageHash)"
                    Write-Host 'Only enter this one-time invitation on the selected tablet.'
                    Write-Host $evt.Value
                    $answer=Read-Host 'Enter the confirmation code from the tablet' -MaskInput
                    if ($answer -cnotmatch '\ALD4-A-[a-zA-Z0-9_.-]+\z' -or $answer.Length -gt 12000 -or $clock.Elapsed.TotalSeconds -ge 90) { throw 'Invalid or expired confirmation.' }
                    $helper.StandardInput.WriteLine($answer)
                }
                'hapApproved' {
                    if ($sdk -or $evt.Value -ine $argsForInstall.ExpectedPackageHash) { throw 'Review mismatch.' }
                    $a=@('-NoLogo','-NoProfile','-NonInteractive','-File',$installer)
                    foreach ($item in $argsForInstall.GetEnumerator()) { $a+=@("-$($item.Key)",[string]$item.Value) }
                    $sdk=New-LabProcess "$PSHOME\pwsh.exe" $a
                    $null=$sdk.StandardOutput.ReadToEndAsync()
                }
                default { throw 'Review unavailable or cancelled. Check the installed version before retrying.' }
            }
            $read=$helper.StandardOutput.ReadLineAsync()
        } elseif ($sdk -and $sdk.HasExited) {
            if ($sdk.ExitCode -ne 0) {
                $helper.StandardInput.WriteLine('failed')
                throw 'The SDK did not verify installation. Check the device.'
            }
            $helper.StandardInput.WriteLine('confirmed')
            $null=$helper.WaitForExit(1800)
            return [pscustomobject]@{Bundle=$Bundle;InstalledCode=$VersionCode;Verified=$true}
        }
    }
    throw 'Approval expired. No automatic retry.'
} finally {
    try { Close-LabProcess $sdk } finally { Close-LabProcess $helper }
}
