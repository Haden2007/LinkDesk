param(
    [string]$ProfilePath = (Join-Path $env:LOCALAPPDATA 'LinkDesk\direct-invitation.dat')
)

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Security
$protected = [IO.File]::ReadAllBytes((Resolve-Path -LiteralPath $ProfilePath).Path)
$plain = [Security.Cryptography.ProtectedData]::Unprotect(
    $protected, $null, [Security.Cryptography.DataProtectionScope]::CurrentUser)
try {
    $invitation = ([Text.Encoding]::UTF8.GetString($plain) | ConvertFrom-Json).Code
    if ($invitation -cnotmatch '^LD-F-[\w-]+\.[\w-]+\.([A-Za-z0-9_-]{43})$') {
        throw 'This profile does not contain a coordinated fixed invitation.'
    }
    $mailbox = [Convert]::FromBase64String($Matches[1].Replace('-', '+').Replace('_', '/') + '=')
    [BitConverter]::ToString($mailbox).Replace('-', '').ToLowerInvariant()
} finally {
    [Array]::Clear($plain, 0, $plain.Length)
}
