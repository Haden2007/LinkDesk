#requires -Version 7.2
# Real-device control experiment. The USB connection is required throughout.
[CmdletBinding(SupportsShouldProcess)]
param(
    [Parameter(Mandatory)][string]$Studio,
    [Parameter(Mandatory)][ValidatePattern('^[A-Za-z0-9_][A-Za-z0-9_-]{3,99}$')][string]$Usb,
    [Parameter(Mandatory)][ValidateRange(1024,65535)][int]$WirelessPort,
    [Parameter(Mandatory)][string]$Hap,
    [Parameter(Mandatory)][ValidateRange(160,199)][int]$VersionCode
)
$ErrorActionPreference = 'Stop'
$hdc = (Resolve-Path -LiteralPath "$Studio\sdk\default\openharmony\toolchains\hdc.exe").Path
$install = "$PSScriptRoot\Install-VerifiedHap.ps1"
$params = @{
    Studio=$Studio;Target=$Usb;Bundle='com.linkdesk.remote';Hap=$Hap;VersionCode=$VersionCode
    ExpectedPackageHash=(Get-FileHash -LiteralPath $Hap -Algorithm SHA256).Hash
}
if (!((& $hdc list targets -v) -match ('^' + [regex]::Escape($Usb) + '\s+USB\s+Connected\s+'))) {
    throw 'Select the connected USB tablet.'
}
$id = [regex]::Matches((& $hdc -t $Usb shell bm get -u) -join ' ', '(?i)\b[0-9a-f]{64}\b')
if ($id.Count -ne 1) { throw 'Cannot identify the USB device.' }
$params.ExpectedDeviceHash = [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData([Convert]::FromHexString($id[0].Value)))
& $install @params -WhatIf
if (!$PSCmdlet.ShouldProcess("com.linkdesk.remote ($VersionCode)",'Test one signed update using the tablet wireless service over USB')) { return }
# Check the official SDK implementation on an unused control port before
# allowing it to connect to the selected device's wireless service.
function Test-Endpoint([int]$Destination, [bool]$Apply) {
    $probe = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0)
    $probe.Start()
    try { $n = $probe.LocalEndpoint.Port } finally { $probe.Stop() }
    $from = "tcp:$n"
    $to = "tcp:$Destination"
    $addr = "127.0.0.1:$n"
    $result = & $hdc -t $Usb fport $from $to
    if ("$result" -notmatch 'result:OK') { throw 'SDK could not create the test connection.' }
    $started = $false
    try {
        $listeners = @(Get-NetTCPConnection -LocalPort $n -State Listen)
        if ($listeners.Count -ne 1 -or $listeners[0].LocalAddress -cne '127.0.0.1' -or
            (Get-Process -Id $listeners[0].OwningProcess).Path -ine $hdc) { throw 'Unexpected local SDK listener.' }
        if (!$Apply) { return }
        $started = $true
        $response = & $hdc tconn $addr
        if ("$response" -notmatch 'Connect OK') { throw 'No authorized HDC connection. Check the tablet.' }
        $params.Target = $addr
        & $install @params
    } finally {
        try { if ($started) { $null = & $hdc tconn $addr -remove } }
        finally {
            $null = & $hdc -t $Usb fport rm $from $to
            if ((& $hdc -t $Usb fport ls) -match "\b${from}\s" -or
                (Get-NetTCPConnection -LocalPort $n -State Listen -ErrorAction SilentlyContinue) -or
                ((& $hdc list targets) -contains $addr)) { throw 'Verify cleanup of the test endpoint.' }
        }
    }
}
Test-Endpoint 1 $false
Test-Endpoint $WirelessPort $true
