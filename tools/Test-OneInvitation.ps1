param(
    [Parameter(Mandatory)][string]$Helper,
    [string]$Go = 'go'
)
$ErrorActionPreference = 'Stop'
$helperPath = (Resolve-Path -LiteralPath $Helper).Path
if (Get-NetTCPConnection -State Listen -LocalPort 57989,57984,58010 -ErrorAction SilentlyContinue) {
    throw 'A controller session is already active.'
}
# Simulate two different network interfaces without changing Windows adapters.
# Only the test clients use overlays. Never ship the resulting binaries.
$dest = Join-Path $PSScriptRoot ('..\obj\onecode-' + [guid]::NewGuid().ToString('N'))
$dest = (New-Item -ItemType Directory -Path $dest).FullName
Push-Location "$PSScriptRoot\p2p"
$vars = @('LINKDESK_TEST_ONLY_V4','LINKDESK_TEST_ONLY_V6','LINKDESK_TEST_IPV6','LINKDESK_TEST_INSTALLED_HELPER')
$prev = @{}
foreach ($key in $vars) { $prev[$key] = [Environment]::GetEnvironmentVariable($key) }
try {
    $main = (Resolve-Path main.go).Path
    $original = [IO.File]::ReadAllText($main)
    $anchor = 'networks = []ice.NetworkType{ice.NetworkTypeUDP6, ice.NetworkTypeUDP4}'
    if ($original.Split($anchor,[StringSplitOptions]::None).Count -ne 2) { throw 'Check ICE network selector.' }
    foreach ($family in 4,6) {
        $source = "$dest\only$family.go"
        $variant = $original.Replace($anchor,"networks = []ice.NetworkType{ice.NetworkTypeUDP$family}")
        # A second IPv6 link-local transport runs alongside ICE. Disable this
        # transport in both isolated clients to test only the requested ICE family.
        $scope = 'scoped = openScopedSockets(media)'
        if (!$variant.Contains($scope)) { throw 'Check scoped IPv6 selector.' }
        [IO.File]::WriteAllText($source, $variant.Replace($scope,'scoped = nil'))
        $mapping = @{Replace=@{$main=$source}} | ConvertTo-Json
        [IO.File]::WriteAllText("$dest\overlay.json",$mapping)
        & $Go build -overlay "$dest\overlay.json" -o "$dest\only$family.exe" .
        if ($LASTEXITCODE) { throw 'Failed to build test controller.' }
        [Environment]::SetEnvironmentVariable("LINKDESK_TEST_ONLY_V$family","$dest\only$family.exe")
    }
    $env:LINKDESK_TEST_INSTALLED_HELPER=$helperPath
    $env:LINKDESK_TEST_IPV6='1'
    & $Go test -count=1 -timeout 145s -v -run 'Test(DualStackOffer|Installed)' .
    if ($LASTEXITCODE) { throw 'Single invitation test failed.' }
} finally {
    foreach ($key in $vars) { [Environment]::SetEnvironmentVariable($key,$prev[$key]) }
    Pop-Location
}
