param(
    [Parameter(Mandatory)][string]$Installer,
    [Parameter(Mandatory)][string]$ExpectedVersion
)

$ErrorActionPreference = 'Stop'
$package = (Resolve-Path -LiteralPath $Installer).Path
$installerApi = New-Object -ComObject WindowsInstaller.Installer
$database = $null
$view = $null
$record = $null
try {
    $database = $installerApi.GetType().InvokeMember('OpenDatabase', 'InvokeMethod', $null, $installerApi, @($package, 0))
    $sql = 'SELECT `Value` FROM `Property` WHERE `Property` = ''ProductVersion'''
    $view = $database.GetType().InvokeMember('OpenView', 'InvokeMethod', $null, $database, @($sql))
    $null = $view.GetType().InvokeMember('Execute', 'InvokeMethod', $null, $view, $null)
    $record = $view.GetType().InvokeMember('Fetch', 'InvokeMethod', $null, $view, $null)
    $version = if ($record) {
        $record.GetType().InvokeMember('StringData', 'GetProperty', $null, $record, @(1))
    }
    if ($version -ne $ExpectedVersion) {
        throw "MSI product version '$version' does not match expected version '$ExpectedVersion'. Rebuild $package."
    }
} finally {
    foreach ($item in $record, $view, $database, $installerApi) {
        if ($null -ne $item) {
            [void][Runtime.InteropServices.Marshal]::FinalReleaseComObject($item)
        }
    }
}
