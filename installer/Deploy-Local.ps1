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

$installDirectory = Join-Path $env:ProgramFiles 'LinkDesk'
$executable = Join-Path $installDirectory 'LinkDesk.exe'
Get-Process -Name LinkDesk -ErrorAction SilentlyContinue |
    Where-Object Path -EQ $executable |
    ForEach-Object {
        if (!$_.CloseMainWindow() -or !$_.WaitForExit(15000)) {
            throw 'Close LinkDesk before installing this update.'
        }
    }

$log = Join-Path $env:TEMP ('LinkDesk-install-' + [guid]::NewGuid().ToString('N') + '.log')
$installScript = @'
$ErrorActionPreference = 'Stop'
$engine = Join-Path $env:SystemRoot 'System32\msiexec.exe'
$arguments = @('/i', ('"' + $package + '"'), '/qn', '/norestart', '/L*v', ('"' + $log + '"'))
$installer = Start-Process $engine -ArgumentList $arguments -WindowStyle Hidden -Wait -PassThru
if ($installer.ExitCode -notin 0, 3010) { exit $installer.ExitCode }

$integrated = Get-Service -Name LinkDeskHostService -ErrorAction SilentlyContinue
$legacy = Get-Service -Name SunshineService -ErrorAction SilentlyContinue
if ($integrated -and $legacy -and $legacy.StartType -eq 'Automatic') {
    Set-Service -Name SunshineService -StartupType Manual
}
exit $installer.ExitCode
'@
$parameters = "`$package = '$($package.Replace("'", "''"))'`n`$log = '$($log.Replace("'", "''"))'`n"
$encoded = [Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($parameters + $installScript))
$powershell = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
$elevated = Start-Process $powershell -ArgumentList @('-NoProfile', '-EncodedCommand', $encoded) `
    -Verb RunAs -WindowStyle Hidden -Wait -PassThru
if ($elevated.ExitCode -notin 0, 3010) {
    throw "LinkDesk installation failed with exit code $($elevated.ExitCode). Log: $log"
}

$installedVersion = (Get-Item -LiteralPath $executable).VersionInfo.ProductVersion
if ($installedVersion -ne $ExpectedVersion) {
    throw "Installed version is $installedVersion. Expected $ExpectedVersion. Log: $log"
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
    Window = $window.MainWindowTitle
    RestartRequired = $elevated.ExitCode -eq 3010
}
