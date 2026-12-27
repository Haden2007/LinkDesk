param(
    [Parameter(Mandatory)]
    [string]$Installer,
    [Parameter(Mandatory)]
    [string]$ExpectedVersion,
    [switch]$PreflightOnly
)

$ErrorActionPreference = 'Stop'
$package = (Resolve-Path -LiteralPath $Installer).Path
if ([IO.Path]::GetExtension($package) -ne '.msi') {
    throw 'Specify a LinkDesk MSI package.'
}
$packageHash = (Get-FileHash -LiteralPath $package -Algorithm SHA256).Hash
& (Join-Path $PSScriptRoot 'Assert-MsiVersion.ps1') -Installer $package -ExpectedVersion $ExpectedVersion

$installDirectory = Join-Path $env:ProgramFiles 'LinkDesk'
$executable = Join-Path $installDirectory 'LinkDesk.exe'
$player = Join-Path $installDirectory 'stream\LinkDeskStream.exe'
$runtimeCheck = Join-Path $PSScriptRoot 'Assert-StreamingRuntime.ps1'
if (!(Test-Path -LiteralPath $runtimeCheck -PathType Leaf) -or
    !(Test-Path -LiteralPath (Join-Path $PSScriptRoot 'StreamingRuntime.txt') -PathType Leaf)) {
    throw 'The LinkDesk installer tools are incomplete. Restore the full installer directory.'
}
$activePlayer = Get-Process -Name LinkDeskStream -ErrorAction SilentlyContinue |
    Where-Object { !$_.Path -or $_.Path -eq $player } | Select-Object -First 1
if ($activePlayer) { throw 'Close the active LinkDesk stream before installing. No update was started.' }
function Test-LinkDeskMediaActive {
    param([string]$InstallRoot)
    # 0.6.80 did not guard its update event. Both Windows helpers create a
    # four-socket loopback group on connection, including file-only sessions.
    # Waiting for a saved invitation by itself does not create this group.
    $helpers = @(Get-Process -Name LinkDeskDirect, LinkDeskIroh -ErrorAction SilentlyContinue |
        Where-Object { !$_.Path -or $_.Path -eq (Join-Path $InstallRoot ('direct\' + $_.Name + '.exe')) })
    if (!$helpers.Count) { return $false }
    $sockets = @(Get-NetUDPEndpoint -ErrorAction Stop |
        Where-Object { $_.LocalAddress -eq '127.0.0.1' -and $_.OwningProcess -in $helpers.Id } |
        Group-Object OwningProcess)
    return [bool]($sockets | Where-Object Count -ge 4 | Select-Object -First 1)
}
if (Test-LinkDeskMediaActive $installDirectory) {
    throw 'A LinkDesk direct session is active. End the connection before updating. The current session was left running.'
}
function Get-LinkDeskInvitationRestore([string]$Directory) {
    # Match InvitationStore. Do not interpret an inaccessible preference as
    # a pre-toggle installation or read the contents of the protected profile.
    $sharing = [IO.FileShare]::Read -bor [IO.FileShare]::Delete
    $settings = Join-Path $Directory 'direct-invitation-enabled.dat'
    $profile = Join-Path $Directory 'direct-invitation.dat'
    try {
        $choice = [IO.File]::Open($settings, 'Open', 'Read', $sharing)
        try {
            if ($choice.Length -lt 1 -or $choice.Length -gt 32) { return $null }
            $reader = [IO.StreamReader]::new($choice, [Text.UTF8Encoding]::new($false, $true))
            try { $value = $reader.ReadToEnd().Trim() } finally { $reader.Dispose() }
            if ([string]::Equals($value, '0', [StringComparison]::Ordinal)) { return $false }
            if (![string]::Equals($value, '1', [StringComparison]::Ordinal)) { return $null }
        } finally { $choice.Dispose() }
    } catch {
        $cause = $_.Exception.GetBaseException()
        if ($cause -isnot [IO.FileNotFoundException] -and $cause -isnot [IO.DirectoryNotFoundException]) { return $null }
    }
    try {
        $file = [IO.File]::Open($profile, 'Open', 'Read', $sharing)
        $file.Dispose()
        return $true
    } catch {
        $cause = $_.Exception.GetBaseException()
        if ($cause -is [IO.FileNotFoundException] -or $cause -is [IO.DirectoryNotFoundException]) { return $false }
        return $null
    }
}
$settingsDirectory = Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'LinkDesk'
$restorePreference = Get-LinkDeskInvitationRestore $settingsDirectory
if ($null -eq $restorePreference) {
    Write-Warning 'Could not read the saved invitation setting. Existing files will be preserved. Only an already running service will be restarted.'
}
function Test-LinkDeskHostReady([string]$Directory, [Net.IPEndPoint[]]$Listeners = $null) {
    # A running service wrapper can be restarting its child. Match HostRoute
    # without opening a test RTSP connection on the user's restored session.
    $base = 47989
    try {
        $marker = Join-Path $Directory 'linkdesk-stream.port'
        try {
            $file = [IO.File]::Open($marker,'Open','Read',([IO.FileShare]::Read -bor [IO.FileShare]::Delete))
            try {
                $buffer = [byte[]]::new(5)
                if ($file.Length -ne 5 -or $file.Read($buffer,0,5) -ne 5) { return $false }
                $value = [Text.Encoding]::ASCII.GetString($buffer)
                if ($value -cnotmatch '\A(47989|42989|40989|31989|29989)\z') { return $false }
                $base = [int]$value
            } finally { $file.Dispose() }
        } catch [IO.FileNotFoundException] {
            # The default port set has no marker.
        }
        if ($null -eq $Listeners) {
            $Listeners = [Net.NetworkInformation.IPGlobalProperties]::GetIPGlobalProperties().GetActiveTcpListeners()
        }
        $ports = @{}
        foreach ($endpoint in $Listeners) {
            if (!$endpoint.Address.Equals([Net.IPAddress]::Loopback) -and
                ($base -ne 47989 -or (!$endpoint.Address.Equals([Net.IPAddress]::Any) -and
                    !$endpoint.Address.Equals([Net.IPAddress]::IPv6Any)))) { continue }
            $ports[$endpoint.Port] = $true
        }
        return [bool]($ports[$base-5] -and $ports[$base] -and $ports[$base+21])
    } catch [IO.IOException], [UnauthorizedAccessException], [System.Security.SecurityException],
            [Net.NetworkInformation.NetworkInformationException], [Net.Sockets.SocketException] {
        return $false
    }
}
if ($PreflightOnly) {
    [pscustomobject]@{
        Version = $ExpectedVersion
        PackageHash = $packageHash
        InstalledVersion = if (Test-Path -LiteralPath $executable) { (Get-Item -LiteralPath $executable).VersionInfo.ProductVersion }
        PreflightOnly = $true
        InvitationSettingReadable = $null -ne $restorePreference
    }
    return
}
$installingUserSid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
$log = Join-Path $env:TEMP ('LinkDesk-install-' + [guid]::NewGuid().ToString('N') + '.log')
$installScript = @'
$ErrorActionPreference = 'Stop'
$executable = Join-Path $env:ProgramFiles 'LinkDesk\LinkDesk.exe'
$player = Join-Path $env:ProgramFiles 'LinkDesk\stream\LinkDeskStream.exe'
# The prompt can stay open long enough for a new stream or a rebuild to start.
if ((Get-FileHash -LiteralPath $package -Algorithm SHA256).Hash -ne $packageHash) { exit 1620 }
if (Get-Process -Name LinkDeskStream -ErrorAction SilentlyContinue |
        Where-Object { !$_.Path -or $_.Path -eq $player }) { exit 1618 }
if (Test-LinkDeskMediaActive (Split-Path -Parent $executable)) { exit 1618 }
$previousHost = Get-Service -Name LinkDeskHostService -ErrorAction SilentlyContinue
# Honor a stop during the consent prompt. The newly launched app re-reads
# user preferences and handles saved invitations with user-level rights.
$restoreHost = $previousHost -and $previousHost.Status -eq 'Running'
Get-Process -Name LinkDesk -ErrorAction SilentlyContinue |
    Where-Object Path -EQ $executable |
    ForEach-Object {
        if ([version]$_.MainModule.FileVersionInfo.FileVersion -ge [version]'0.6.33') {
            & $executable --exit-for-update
        } elseif (!$_.CloseMainWindow()) { exit 1618 }
        if (!$_.WaitForExit(15000)) { exit 1618 }
    }
$engine = Join-Path $env:SystemRoot 'System32\msiexec.exe'
$arguments = @('/i', ('"' + $package + '"'), '/qn', '/norestart', '/L*v', ('"' + $log + '"'))
$installer = Start-Process $engine -ArgumentList $arguments -WindowStyle Hidden -Wait -PassThru
if ($installer.ExitCode -notin 0, 3010) { exit $installer.ExitCode }

if (Get-NetFirewallRule -DisplayName 'LinkDesk Direct Invitation (TCP)' -ErrorAction SilentlyContinue) {
    # Older local deployments installed this rule outside Windows Installer.
    Get-NetFirewallRule -Name 'LinkDesk-IPv6-Invitation-TCP' -ErrorAction SilentlyContinue |
        Remove-NetFirewallRule
}

$integrated = Get-Service -Name LinkDeskHostService -ErrorAction SilentlyContinue
$legacy = Get-Service -Name SunshineService -ErrorAction SilentlyContinue
if ($integrated) {
    $sc = Join-Path $env:SystemRoot 'System32\sc.exe'
    $descriptor = & $sc sdshow $integrated.Name
    if ($LASTEXITCODE -ne 0) { throw 'Could not read the LinkDesk host service permissions.' }
    $sddl = ($descriptor | Where-Object { $_ -match '^[OGDS]:' }) -join ''
    $security = [Security.AccessControl.CommonSecurityDescriptor]::new($false, $false, $sddl)
    $sid = [Security.Principal.SecurityIdentifier]::new($installingUserSid)
    # Allow this Windows account to start and stop this service. Configuration
    # and all other existing service permissions stay under Windows control.
    $security.DiscretionaryAcl.AddAccess('Allow', $sid, 0x30, 'None', 'None')
    & $sc sdset $integrated.Name ($security.GetSddlForm('Access')) | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not assign LinkDesk host service start and stop permissions.' }
}
if ($integrated -and $legacy -and $legacy.StartType -eq 'Automatic') {
    Set-Service -Name SunshineService -StartupType Manual
}
if ($restoreHost) {
    if (!$integrated) { throw 'The previously running LinkDesk host service is missing after installation.' }
    if ($integrated.Status -ne 'Running') {
        Start-Service -InputObject $integrated
        $integrated.WaitForStatus('Running', [TimeSpan]::FromSeconds(15))
    }
}
exit $installer.ExitCode
'@
$parameters = 'function Test-LinkDeskMediaActive {' + (Get-Item Function:\Test-LinkDeskMediaActive).Definition + "}`n"
$parameters += "`$package = '$($package.Replace("'", "''"))'`n`$log = '$($log.Replace("'", "''"))'`n`$installingUserSid = '$installingUserSid'`n"
$parameters += "`$packageHash = '$packageHash'`n"
$encoded = [Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($parameters + $installScript))
$powershell = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
try {
    $elevated = Start-Process $powershell -ArgumentList @('-NoProfile', '-EncodedCommand', $encoded) `
        -Verb RunAs -WindowStyle Hidden -Wait -PassThru
} catch {
    if ($_.Exception.GetBaseException().NativeErrorCode -eq 1223) {
        throw 'Windows did not approve elevation (1223). LinkDesk was not closed or updated.'
    }
    throw
}
if ($elevated.ExitCode -eq 1618 -and !(Test-Path -LiteralPath $log)) {
    throw 'Close LinkDesk and its active streams before installing this update.'
}
if ($elevated.ExitCode -eq 1620 -and !(Test-Path -LiteralPath $log)) {
    throw 'The LinkDesk package changed during approval. No update was started.'
}
if ($elevated.ExitCode -notin 0, 3010) {
    throw "LinkDesk installation failed with exit code $($elevated.ExitCode). Log: $log"
}
if ($elevated.ExitCode -eq 3010) {
    throw "Windows Installer returned 3010. Restart Windows before verifying LinkDesk or starting a stream. Log: $log"
}

$installedVersion = (Get-Item -LiteralPath $executable).VersionInfo.ProductVersion
if ($installedVersion -ne $ExpectedVersion) {
    throw "Installed version is $installedVersion. Expected $ExpectedVersion. Log: $log"
}
$qtVersion = & $runtimeCheck -Directory (Split-Path -Parent $player)
foreach ($relative in @('stream\LinkDeskStream.exe','host\sunshine.exe','direct\LinkDeskDirect.exe','direct\LinkDeskIroh.exe')) {
    if (!(Test-Path -LiteralPath (Join-Path $installDirectory $relative) -PathType Leaf)) {
        throw "Windows Installer did not install a required file: $relative"
    }
}

$directHelper = Join-Path $installDirectory 'direct\LinkDeskDirect.exe'
$firewallRules = @(
    @{ DisplayName = 'LinkDesk Direct Invitation (TCP)'; Protocol = 'TCP'; LocalPort = '48108' }
    @{ DisplayName = 'LinkDesk Direct Streaming (UDP)'; Protocol = 'UDP'; LocalPort = 'Any' }
)
foreach ($expectedRule in $firewallRules) {
    $rule = Get-NetFirewallRule -PolicyStore ActiveStore -DisplayName $expectedRule.DisplayName -ErrorAction SilentlyContinue
    $ports = $rule | Get-NetFirewallPortFilter
    $program = $rule | Get-NetFirewallApplicationFilter
    if (!$rule -or $rule.Enabled -ne 'True' -or $rule.Direction -ne 'Inbound' -or
        $rule.Action -ne 'Allow' -or $rule.Profile -ne 'Any' -or
        $ports.Protocol -ne $expectedRule.Protocol -or $ports.LocalPort -ne $expectedRule.LocalPort -or
        $program.Program -ne $directHelper) {
        throw "The active LinkDesk firewall rule could not be verified: $($expectedRule.DisplayName)."
    }
}

$desktop = [Environment]::GetFolderPath('Desktop')
$shortcutPath = Join-Path $desktop ('LinkDesk ' + [char]0x8FDC + [char]0x7A0B + '.lnk')
$shell = New-Object -ComObject WScript.Shell
$shortcut = $shell.CreateShortcut($shortcutPath)
$shortcut.TargetPath = $executable
$shortcut.WorkingDirectory = $installDirectory
$shortcut.Arguments = ''
$shortcut.IconLocation = "$executable,0"
$shortcut.Save()

$saved = $shell.CreateShortcut($shortcutPath)
if ($saved.TargetPath -ne $executable -or $saved.IconLocation -ne "$executable,0" -or
    $saved.WorkingDirectory -ne $installDirectory -or $saved.Arguments) {
    throw "Could not verify the shortcut at $shortcutPath."
}
Start-Process -FilePath $shortcutPath
$deadline = (Get-Date).AddSeconds(30)
$stableId = 0
$stableSamples = 0
do {
    $window = Get-Process -Name LinkDesk -ErrorAction SilentlyContinue |
        Where-Object { $_.Path -eq $executable -and $_.MainWindowTitle -like '*LinkDesk*' -and $_.Responding } |
        Select-Object -First 1
    if (!$window) { $stableSamples = 0 }
    elseif ($window.Id -ne $stableId) { $stableId = $window.Id; $stableSamples = 1 }
    else { $stableSamples++ }
    if ($stableSamples -ge 5) { break }
    Start-Sleep -Milliseconds 300
} while ((Get-Date) -lt $deadline)
if ($stableSamples -lt 5) { throw 'The shortcut was updated, but a responsive LinkDesk window could not be verified.' }
$receiverReady = $null
if ((Get-LinkDeskInvitationRestore $settingsDirectory) -eq $true) {
    $restoredHost = Get-Service -Name LinkDeskHostService
    $restoredHost.WaitForStatus('Running', [TimeSpan]::FromSeconds(20))
    $clock = [Diagnostics.Stopwatch]::StartNew()
    do {
        $receiverReady = Test-LinkDeskHostReady (Join-Path $installDirectory 'host')
        if ($receiverReady) { break }
        Start-Sleep -Milliseconds 500
    } while ($clock.Elapsed.TotalSeconds -lt 60)
    if (!$receiverReady) {
        throw "LinkDesk $installedVersion was installed and the shortcut works, but streaming is not ready. Use Check this PC in Quick guide. Log: $log"
    }
}

[pscustomobject]@{
    Version = $installedVersion
    Executable = $executable
    Shortcut = $shortcutPath
    FirewallRules = $firewallRules.DisplayName -join ', '
    Window = $window.MainWindowTitle
    StreamingReady = $receiverReady
    QtVersion = $qtVersion
    PackageHash = $packageHash
    RestartRequired = $elevated.ExitCode -eq 3010
}
