param(
    [Parameter(Mandatory)]
    [string]$Installer,
    [Parameter(Mandatory)]
    [string]$ExpectedVersion
)

$ErrorActionPreference = 'Stop'
$package = (Resolve-Path -LiteralPath $Installer).Path
if ([IO.Path]::GetExtension($package) -ne '.msi') {
    throw 'Specify a LinkDesk MSI package.'
}
& (Join-Path $PSScriptRoot 'Assert-MsiVersion.ps1') -Installer $package -ExpectedVersion $ExpectedVersion

$installDirectory = Join-Path $env:ProgramFiles 'LinkDesk'
$executable = Join-Path $installDirectory 'LinkDesk.exe'
$settingsDirectory = Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'LinkDesk'
$invitation = Join-Path $settingsDirectory 'direct-invitation.dat'
$preference = Join-Path $settingsDirectory 'direct-invitation-enabled.dat'
$installingUserSid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
$resumeInvitation = (Test-Path -LiteralPath $invitation -PathType Leaf) -and
    (!(Test-Path -LiteralPath $preference) -or (Get-Content -LiteralPath $preference -Raw).Trim() -eq '1')
$log = Join-Path $env:TEMP ('LinkDesk-install-' + [guid]::NewGuid().ToString('N') + '.log')
$installScript = @'
$ErrorActionPreference = 'Stop'
$executable = Join-Path $env:ProgramFiles 'LinkDesk\LinkDesk.exe'
$previousHost = Get-Service -Name LinkDeskHostService -ErrorAction SilentlyContinue
$restoreHost = $resumeInvitation -or ($previousHost -and $previousHost.Status -eq 'Running')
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
$resumeValue = if ($resumeInvitation) { '$true' } else { '$false' }
$parameters = "`$package = '$($package.Replace("'", "''"))'`n`$log = '$($log.Replace("'", "''"))'`n`$resumeInvitation = $resumeValue`n`$installingUserSid = '$installingUserSid'`n"
$encoded = [Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($parameters + $installScript))
$powershell = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
$elevated = Start-Process $powershell -ArgumentList @('-NoProfile', '-EncodedCommand', $encoded) `
    -Verb RunAs -WindowStyle Hidden -Wait -PassThru
if ($elevated.ExitCode -eq 1618 -and !(Test-Path -LiteralPath $log)) {
    throw 'Close LinkDesk before installing this update.'
}
if ($elevated.ExitCode -notin 0, 3010) {
    throw "LinkDesk installation failed with exit code $($elevated.ExitCode). Log: $log"
}

$installedVersion = (Get-Item -LiteralPath $executable).VersionInfo.ProductVersion
if ($installedVersion -ne $ExpectedVersion) {
    throw "Installed version is $installedVersion. Expected $ExpectedVersion. Log: $log"
}
if ($resumeInvitation -and (Get-Service -Name 'LinkDeskHostService').Status -ne 'Running') {
    throw 'The update installed, but Windows did not resume the host service for the saved invitation.'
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
if ($saved.TargetPath -ne $executable -or $saved.IconLocation -ne "$executable,0") {
    throw "Could not verify the shortcut at $shortcutPath."
}
Start-Process -FilePath $shortcutPath
$deadline = (Get-Date).AddSeconds(15)
do {
    $window = Get-Process -Name LinkDesk -ErrorAction SilentlyContinue |
        Where-Object { $_.Path -eq $executable -and $_.MainWindowTitle -like '*LinkDesk*' } |
        Select-Object -First 1
    if ($window) { break }
    Start-Sleep -Milliseconds 300
} while ((Get-Date) -lt $deadline)
if (!$window) { throw 'The shortcut was updated, but the LinkDesk window could not be verified.' }

[pscustomobject]@{
    Version = $installedVersion
    Executable = $executable
    Shortcut = $shortcutPath
    FirewallRules = $firewallRules.DisplayName -join ', '
    Window = $window.MainWindowTitle
    RestartRequired = $elevated.ExitCode -eq 3010
}
