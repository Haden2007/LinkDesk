#requires -Version 7.2
# Parse the real installer but run only the read-only settings helper on
# fixtures. Do not dot-source the installer, invoke UAC or alter real profiles.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$source = Join-Path $root 'installer\Deploy-Local.ps1'
$errors = $null
$tree = [Management.Automation.Language.Parser]::ParseFile($source, [ref]$null, [ref]$errors)
if ($errors) { throw $errors }
$readiness = $tree.Find({ param($item)
    $item -is [Management.Automation.Language.FunctionDefinitionAst] -and
        $item.Name -eq 'Test-LinkDeskHostReady'
}, $true)
if (!$readiness) { throw 'Missing post-install stream check.' }
& {
    . ([scriptblock]::Create($readiness.Extent.Text))
    $dir = [IO.Directory]::CreateTempSubdirectory('linkdesk-ready-').FullName
    $marker = Join-Path $dir 'linkdesk-stream.port'
    function Get-LinkDeskFixtureEndpoints([int]$Base, [string]$Address = '127.0.0.1') {
        foreach ($offset in -5,0,21) {
            [Net.IPEndPoint]::new([Net.IPAddress]::Parse($Address),($Base + $offset))
        }
    }
    try {
        $standard = Get-LinkDeskFixtureEndpoints 47989 '0.0.0.0'
        if (!(Test-LinkDeskHostReady $dir $standard)) { throw 'Legacy group not recognized.' }
        foreach ($base in 47989,42989,40989,31989,29989) {
            [IO.File]::WriteAllText($marker,"$base")
            $full = Get-LinkDeskFixtureEndpoints $base
            if (!(Test-LinkDeskHostReady $dir $full)) { throw "Missing local route $base" }
            foreach ($skip in 0,1,2) {
                $partial = $full[(0..2 | Where-Object { $_ -ne $skip })]
                if (Test-LinkDeskHostReady $dir $partial) { throw "Partial route accepted $base" }
            }
            if ($base -ne 47989 -and (Test-LinkDeskHostReady $dir (Get-LinkDeskFixtureEndpoints $base '0.0.0.0'))) {
                throw "Non-loopback fallback accepted $base"
            }
        }
        foreach ($bad in '', '47988', '47989 ', '47989x', ' 4798', 'BOGUS') {
            [IO.File]::WriteAllText($marker,$bad)
            if (Test-LinkDeskHostReady $dir $standard) { throw 'Invalid marker accepted.' }
        }
        [IO.File]::WriteAllText($marker,'47989')
        $locked = [IO.File]::Open($marker,'Open','Read','None')
        try { if (Test-LinkDeskHostReady $dir $standard) { throw 'Locked marker accepted.' } }
        finally { $locked.Dispose() }
        Write-Output 'PASS 32 post-install readiness cases without network access.'
    } finally {
        [IO.File]::Delete($marker)
        [IO.Directory]::Delete($dir)
    }
}
$guard = $tree.Find({ param($item)
    $item -is [Management.Automation.Language.FunctionDefinitionAst] -and
        $item.Name -eq 'Test-LinkDeskMediaActive'
}, $true)
if (!$guard) { throw 'Missing media guard.' }
# The separate scope avoids installing mocks in the caller. Test the same
# text that the installer passes to Windows PowerShell after consent.
& {
    . ([scriptblock]::Create($guard.Extent.Text))
    $definition = 'function Test-LinkDeskMediaActive {' +
        (Get-Item Function:\Test-LinkDeskMediaActive).Definition + '}'
    . ([scriptblock]::Create($definition))
    $base = Join-Path $root 'obj\mock-pc'
    function Get-Process {
        [CmdletBinding()] param([string[]]$Name)
        [pscustomobject]@{ Name='LinkDeskDirect'; Path="$base\direct\LinkDeskDirect.exe"; Id=12 }
        [pscustomobject]@{ Name='LinkDeskIroh'; Path="$base\direct\LinkDeskIroh.exe"; Id=34 }
        [pscustomobject]@{ Name='LinkDeskDirect'; Path="$base\lab\LinkDeskDirect.exe"; Id=78 }
    }
    function Get-NetUDPEndpoint {
        [CmdletBinding()] param()
        foreach ($owner in $owners) { [pscustomobject]@{ OwningProcess=$owner; LocalAddress='127.0.0.1' } }
        foreach ($i in 1..9) { [pscustomobject]@{ OwningProcess=12; LocalAddress='0.0.0.0' } }
    }
    foreach ($row in @(
        @{ owners=@(); active=$false },
        @{ owners=@(78,78,78,78); active=$false },
        @{ owners=@(12,12,34,34); active=$false },
        @{ owners=@(12,12,12,12); active=$true },
        @{ owners=@(34,34,34,34); active=$true }
    )) {
        $owners = $row.owners
        if ((Test-LinkDeskMediaActive $base) -ne $row.active) { throw 'Incorrect media decision.' }
    }
    Write-Output 'PASS 5 media checks including waiting invites, separate processes and both connected helpers.'
}
$helper = $tree.Find({ param($item)
    $item -is [Management.Automation.Language.FunctionDefinitionAst] -and
        $item.Name -eq 'Get-LinkDeskInvitationRestore'
}, $true)
if (!$helper) { throw 'Restore decision is missing.' }
. ([scriptblock]::Create($helper.Extent.Text))
$work = Join-Path $root ('obj\invite-preflight-' + [guid]::NewGuid().ToString('N'))
$preference = Join-Path $work 'direct-invitation-enabled.dat'
$profile = Join-Path $work 'direct-invitation.dat'
$checks = 0
function Assert-LinkDeskDecision($Expected) {
    $result = Get-LinkDeskInvitationRestore $work
    if (($null -eq $result) -ne ($null -eq $Expected) -or $result -ne $Expected) { throw "Decision $script:checks failed." }
    $script:checks++
}
Assert-LinkDeskDecision $false
[void][IO.Directory]::CreateDirectory($work)
try {
    Assert-LinkDeskDecision $false
    [IO.File]::WriteAllText($profile, 'fixture')
    Assert-LinkDeskDecision $true
    foreach ($value in '1', ' 1 ', ('1' + [Environment]::NewLine)) {
        [IO.File]::WriteAllText($preference, $value)
        Assert-LinkDeskDecision $true
    }
    [IO.File]::WriteAllText($preference, '0')
    Assert-LinkDeskDecision $false
    foreach ($value in '', 'yes', '00', '2', ('1' + ' ' * 32), ('1' + [char]0), ('1' + [char]0xad), ('0' + [char]0x200b)) {
        [IO.File]::WriteAllText($preference, $value)
        Assert-LinkDeskDecision $null
    }
    [IO.File]::WriteAllBytes($preference, [byte[]]@(255,49))
    Assert-LinkDeskDecision $null
    [IO.File]::WriteAllText($preference, '1')
    foreach ($file in @($profile, $preference)) {
        $lock = [IO.File]::Open($file,'Open','Read','None')
        try { Assert-LinkDeskDecision $null } finally { $lock.Dispose() }
    }
    if ([IO.File]::ReadAllText($profile) -cne 'fixture') { throw 'Fixture was overwritten.' }
    [IO.File]::Delete($profile)
    Assert-LinkDeskDecision $false
    Write-Output "PASS $checks invitation restore cases without installation or elevation."
} finally {
    [IO.File]::Delete($preference)
    [IO.File]::Delete($profile)
    [IO.Directory]::Delete($work)
}
