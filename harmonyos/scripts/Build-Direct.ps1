param(
    [Parameter(Mandatory)][string]$Go,
    [Parameter(Mandatory)][string]$NativeSdk,
    [string]$Project = (Split-Path -Parent $PSScriptRoot),
    [switch]$VideoLab
)

$ErrorActionPreference = 'Stop'
$Go = (Resolve-Path -LiteralPath $Go).Path
$NativeSdk = (Resolve-Path -LiteralPath $NativeSdk).Path
$Project = (Resolve-Path -LiteralPath $Project).Path
$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$output = Join-Path $Project 'entry\libs\arm64-v8a'
$sysroot = (Join-Path $NativeSdk 'sysroot').Replace('\', '/')
$buildEnvironment = @{
    GOOS = 'openharmony'
    GOARCH = 'arm64'
    CGO_ENABLED = '1'
    CC = 'clang.exe'
    CGO_CFLAGS = "--target=aarch64-linux-ohos ""--sysroot=$sysroot"""
    CGO_LDFLAGS = "--target=aarch64-linux-ohos ""--sysroot=$sysroot"""
    PATH = ((Join-Path $NativeSdk 'llvm\bin') + ';' + $env:PATH)
}

$previousEnvironment = @{}
Push-Location (Join-Path $root 'tools\p2p')
try {
    foreach ($name in $buildEnvironment.Keys) {
        $previousEnvironment[$name] = [Environment]::GetEnvironmentVariable($name)
        [Environment]::SetEnvironmentVariable($name, $buildEnvironment[$name])
    }
    New-Item -ItemType Directory -Path $output -Force | Out-Null
    $extra = @()
    if ($VideoLab) {
        if ($Project -eq (Split-Path -Parent $PSScriptRoot)) { throw 'Use an isolated VideoLab staging directory.' }
        $extra = @('-tags','linkdesk_video_lab')
    }
    & $Go build @extra -trimpath -buildmode=c-shared '-ldflags=-extldflags=-Wl,-soname,liblinkdesk_direct.so' `
        -o (Join-Path $output 'liblinkdesk_direct.so') .
    if ($LASTEXITCODE -ne 0) {
        throw 'LinkDesk IPv4 direct module build failed.'
    }
} finally {
    foreach ($name in $previousEnvironment.Keys) {
        [Environment]::SetEnvironmentVariable($name, $previousEnvironment[$name])
    }
    Pop-Location
}
