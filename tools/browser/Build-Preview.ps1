[CmdletBinding()]
param(
    [string]$Go = 'go.exe',
    [string]$OutputDirectory = (Join-Path $PSScriptRoot '../../dist'),
    [string]$FfmpegPath,
    [string]$CloudflaredPath
)

$ErrorActionPreference = 'Stop'
$output = (New-Item -Path $OutputDirectory -ItemType Directory -Force).FullName
$binary = Join-Path $output 'LinkDesk-Browser-Preview.exe'
Push-Location -LiteralPath $PSScriptRoot
try {
    & $Go build -trimpath -o $binary .
    if ($LASTEXITCODE -ne 0) { throw "Go build failed ($LASTEXITCODE)" }
} finally {
    Pop-Location
}

Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'README.md') -Destination (Join-Path $output 'LinkDesk-Browser-README.md')
if ($FfmpegPath) {
    $ffmpeg = (Resolve-Path -LiteralPath $FfmpegPath).Path
    $cloudflared = if ($CloudflaredPath) { (Resolve-Path -LiteralPath $CloudflaredPath).Path }
    $modes = [ordered]@{ 'Local' = '' }
    if ($cloudflared) { $modes['Cloudflare'] = ' -quick-tunnel "' + $cloudflared.Replace('%', '%%') + '"' }
    foreach ($mode in $modes.Keys) {
        $lines = @(
            '@echo off',
            'chcp 65001 >nul',
            'setlocal DisableDelayedExpansion',
            ('"%~dp0LinkDesk-Browser-Preview.exe" -ffmpeg "' + $ffmpeg.Replace('%', '%%') + '"' + $modes[$mode]),
            'if errorlevel 1 pause'
        )
        $destination = Join-Path $output "Start-LinkDesk-Browser-$mode.cmd"
        [IO.File]::WriteAllLines($destination, [string[]]$lines, [Text.UTF8Encoding]::new($false))
    }
}

Get-Item -LiteralPath $binary
