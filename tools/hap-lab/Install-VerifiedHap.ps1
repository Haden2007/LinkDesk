#requires -Version 7.2
<#
One local deployment to a named, already connected HDC target.
No discovery, tconn, forwarding, signing, uninstall or automatic retry.
#>
[CmdletBinding(SupportsShouldProcess)]
param(
    [Parameter(Mandatory)][string]$Studio,
    [Parameter(Mandatory)][ValidatePattern('^(?:[A-Za-z0-9_-]{4,100}|127\.0\.0\.1:[0-9]{1,5})$')][string]$Target,
    [Parameter(Mandatory)][ValidatePattern('^[A-Za-z][A-Za-z0-9_]*(?:\.[A-Za-z][A-Za-z0-9_]*)+$')][string]$Bundle,
    [Parameter(Mandatory)][string]$Hap,
    [Parameter(Mandatory)][ValidateRange(1,2147483647)][long]$VersionCode,
    [ValidatePattern('^[0-9a-fA-F]{64}$')][string]$ExpectedDeviceHash,
    [ValidatePattern('^[0-9a-fA-F]{64}$')][string]$ExpectedPackageHash,
    [switch]$CheckLinkDeskVoice
)
$ErrorActionPreference = 'Stop'
$hdc = (Resolve-Path -LiteralPath "$Studio\sdk\default\openharmony\toolchains\hdc.exe").Path
$java = (Resolve-Path -LiteralPath "$Studio\jbr\bin\java.exe").Path
$signTool = (Resolve-Path -LiteralPath "$Studio\sdk\default\openharmony\toolchains\lib\hap-sign-tool.jar").Path
$path = (Get-Item -LiteralPath $Hap -Force).FullName
if ([IO.Path]::GetExtension($path) -ine '.hap' -or $path.StartsWith('\\') -or
    $Target.StartsWith('-') -or $Target.Contains("`n") -or $Bundle.Contains("`n")) {
    throw 'Expected a local HAP, one target and an exact bundle name.'
}

function Invoke-LabProcess([string]$Exe, [string[]]$Arguments, [int]$Seconds = 12) {
    $info = [Diagnostics.ProcessStartInfo]::new($Exe)
    $info.UseShellExecute = $false
    $info.CreateNoWindow = $true
    $info.RedirectStandardOutput = $true
    $info.RedirectStandardError = $true
    foreach ($argument in $Arguments) { $info.ArgumentList.Add($argument) }
    $process = [Diagnostics.Process]::Start($info)
    try {
        $stdout = $process.StandardOutput.ReadToEndAsync()
        $stderr = $process.StandardError.ReadToEndAsync()
        if (!$process.WaitForExit(1000 * $Seconds)) {
            $process.Kill()
            throw 'Local client timed out. Check the installed version before trying again.'
        }
        if ($process.ExitCode -ne 0) {
            $message = $stdout.GetAwaiter().GetResult() + $stderr.GetAwaiter().GetResult()
            if ($message -match '\b9568423\b') { throw 'The system rejected this provisioning profile (9568423).' }
            throw "Local SDK command failed with exit code $($process.ExitCode)."
        }
        # Never print package paths, device identifiers, certificates or raw dumps.
        return $stdout.GetAwaiter().GetResult() + $stderr.GetAwaiter().GetResult()
    } finally { $process.Dispose() }
}

function Assert-LabTarget {
    $list = Invoke-LabProcess $hdc @('list','targets','-v')
    $rows = @($list -split '\r?\n' | Where-Object { ($_ -split '\s+')[0] -ceq $Target })
    if ($rows.Count -ne 1 -or $rows[0] -cnotmatch '^\S+\s+(USB|TCP)\s+Connected\s+') {
        throw 'The specified HDC target is not connected. No fallback device will be used.'
    }
    if ($script:devicePin -and (Get-DeviceHash) -ine $script:devicePin) {
        throw 'Target identity changed. Installation cancelled.'
    }
}

function Get-DeviceHash {
    $id = Invoke-LabProcess $hdc @('-t',$Target,'shell','bm','get','-u')
    $tokens = [regex]::Matches($id, '(?i)\b[0-9a-f]{64}\b')
    if ($tokens.Count -ne 1) { throw 'Cannot establish target identity.' }
    return [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData([Convert]::FromHexString($tokens[0].Value)))
}

function Assert-LabProfile([string]$Profile) {
    try {
        $cms = [Security.Cryptography.Pkcs.SignedCms]::new()
        $cms.Decode([IO.File]::ReadAllBytes($Profile))
        $cms.CheckSignature($true)
        $meta = [Text.Encoding]::UTF8.GetString($cms.ContentInfo.Content) | ConvertFrom-Json -AsHashtable
    } catch { throw 'Cannot verify the provisioning profile.' }
    if ($meta.'bundle-info'.'bundle-name' -cne $Bundle) { throw 'Profile bundle mismatch.' }
    if ($meta.type -ceq 'debug' -and $script:devicePin) {
        foreach ($id in $meta.'debug-info'.'device-ids') {
            if ($id -match '^[0-9a-f]{64}$' -and
                [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData([Convert]::FromHexString($id))) -ieq $script:devicePin) { return }
        }
        throw 'This device is not in the debug profile. No package was sent.'
    }
}

function Read-LabVersion {
    Assert-LabTarget
    $list = Invoke-LabProcess $hdc @('-t',$Target,'shell','bm','dump','-a')
    $names = @($list -split '\r?\n' | ForEach-Object { $_.Trim() } | Where-Object { $_ -cmatch '^[a-zA-Z][\w.]+\.[\w]+$' })
    if (!$names.Count) { throw 'Cannot verify the target package list.' }
    if ($names -cnotcontains $Bundle) { return $null }
    $dump = Invoke-LabProcess $hdc @('-t',$Target,'shell','bm','dump','-n',$Bundle)
    $index = $dump.IndexOf('{')
    if ($index -lt 0) { throw 'Package metadata unavailable.' }
    try { $meta = ConvertFrom-Json -AsHashtable -InputObject $dump.Substring($index) }
    catch { throw 'Invalid package metadata.' }
    if ($meta.applicationInfo.bundleName -cne $Bundle -or !$meta.versionCode) { throw 'Unexpected installed application.' }
    return [pscustomobject]@{ Code=[long]$meta.versionCode; Name=$meta.versionName; First=$meta.firstInstallTime; UID=$meta.applicationInfo.uid }
}

$script:devicePin = $ExpectedDeviceHash
Assert-LabTarget
if (!$script:devicePin) {
    if ($Target.StartsWith('127.0.0.1:')) {
        $model = (Invoke-LabProcess $hdc @('-t',$Target,'shell','param','get','const.product.model')).Trim()
        if ($model -cne 'emulator') { throw 'A physical loopback target requires a preselected device hash.' }
    } else {
        $script:devicePin = Get-DeviceHash
    }
}
$file = [IO.File]::Open($path, 'Open', 'Read', 'Read')
try {
    if ($ExpectedPackageHash) {
        if ([Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($file)) -ine $ExpectedPackageHash) {
            throw 'The approved package changed.'
        }
        $file.Position = 0
    }
    $archive = [IO.Compression.ZipArchive]::new($file, 'Read', $true)
    try {
        $entries = @($archive.Entries | Where-Object FullName -IEQ 'module.json')
        if ($entries.Count -ne 1 -or $entries[0].Length -gt 1048576) { throw 'Invalid HAP manifest.' }
        $reader = [IO.StreamReader]::new($entries[0].Open())
        try { $app = (ConvertFrom-Json -InputObject $reader.ReadToEnd() -AsHashtable).app }
        catch { throw 'Invalid HAP manifest JSON.' }
        finally { $reader.Dispose() }
    } finally { $archive.Dispose() }
    if ($app.bundleName -cne $Bundle -or [long]$app.versionCode -ne $VersionCode -or !$app.versionName) {
        throw 'Bundle or version does not match the requested deployment.'
    }
    $check = [IO.Directory]::CreateDirectory((Join-Path ([IO.Path]::GetTempPath()) ('linkdesk-verify-' + [guid]::NewGuid().ToString('N')))).FullName
    try {
        $verified = Invoke-LabProcess $java @('-jar',$signTool,'verify-app','-inFile',$path,'-outCertChain',"$check\chain.cer",'-outProfile',"$check\profile.p7b") 45
        if ($verified -notmatch 'verify-app success') { throw 'Signature verification did not succeed.' }
        Assert-LabProfile "$check\profile.p7b"
    } finally {
        foreach ($name in 'chain.cer','profile.p7b') {
            $artifact = Join-Path $check $name
            # Always dispose of this run's SDK outputs, including in -WhatIf mode.
            [IO.File]::Delete($artifact)
        }
        [IO.Directory]::Delete($check)
    }
    if ($CheckLinkDeskVoice) {
        if ($Bundle -cne 'com.linkdesk.remote') { throw 'The voice check applies to the LinkDesk client only.' }
        # A signed incremental build can contain an older native object.
        # Inspect the final package while it is still held against replacement.
        $verification = & "$PSScriptRoot\..\voice\Test-HapVoice.ps1" -Studio $Studio -Hap $path -ExpectedCode $VersionCode
        if (!$verification.MicrophoneInUseOnly -or $verification.Synthetic) {
            throw 'A production LinkDesk voice adapter is required.'
        }
    }
    $before = Read-LabVersion
    if ($before -and $VersionCode -le $before.Code) { throw 'The installed version is equal or newer.' }
    if (!$PSCmdlet.ShouldProcess("$Bundle ($VersionCode)", 'Install verified HAP on the selected device')) { return }
    Assert-LabTarget
    $arguments = @('-t',$Target,'install')
    if ($before) { $arguments += '-r' }
    $result = Invoke-LabProcess $hdc ($arguments + @($path)) 120
    if ($result -notmatch 'install bundle successfully' -or $result -match 'fail|error:') {
        if ($result -match '\b9568423\b') { throw 'The system rejected this provisioning profile (9568423).' }
        throw 'No successful HDC install acknowledgement. Check the device. No uninstall or retry attempted.'
    }
    $after = Read-LabVersion
    if (!$after -or $after.Code -ne $VersionCode -or $after.Name -cne $app.versionName) {
        throw 'Installation not confirmed by device readback.'
    }
    if ($before -and (!$before.First -or $after.First -ne $before.First -or !$before.UID -or $after.UID -ne $before.UID)) {
        throw 'Application identity continuity not confirmed.'
    }
    [pscustomobject]@{Bundle=$Bundle; PreviousCode=$before.Code; InstalledCode=$after.Code; Version=$after.Name; UpdatedInPlace=[bool]$before}
} finally { $file.Dispose() }
