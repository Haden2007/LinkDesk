param(
    [Parameter(Mandatory)][string]$Go,
    [Parameter(Mandatory)][string]$Ndk,
    [Parameter(Mandatory)][string]$Output
)

$ErrorActionPreference = 'Stop'
$Go = (Resolve-Path -LiteralPath $Go).Path
$ndkPath = (Resolve-Path -LiteralPath $Ndk).Path
$toolchain = Join-Path $ndkPath 'toolchains\llvm\prebuilt\windows-x86_64'
$clang = Join-Path $toolchain 'bin\clang.exe'
$destination = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Output)
$targets = @{
    'arm64-v8a' = @('arm64', 'aarch64-linux-android21')
    'armeabi-v7a' = @('arm', 'armv7a-linux-androideabi21')
    'x86_64' = @('amd64', 'x86_64-linux-android21')
    'x86' = @('386', 'i686-linux-android21')
}

$saved = @{}
foreach ($name in 'GOOS','GOARCH','CGO_ENABLED','CC','CGO_CFLAGS','CGO_LDFLAGS') {
    $saved[$name] = [Environment]::GetEnvironmentVariable($name)
}
Push-Location (Join-Path (Split-Path -Parent $PSScriptRoot) 'tools\p2p')
try {
    # ICE excludes scoped link-local IPv6. Keep Android interface enumeration
    # without writing to the Go runtime's private IPv6 zone cache.
    $anetDir = & $Go list -m -f '{{.Dir}}' github.com/wlynxg/anet
    if ($LASTEXITCODE -ne 0 -or !$anetDir) { throw 'Could not locate Android network dependency.' }
    $original = Join-Path $anetDir 'interface_android.go'
    $source = [IO.File]::ReadAllText($original).Replace("`r`n", "`n")
    if (([regex]::Matches($source, 'zoneCache(?:X)?\.update')).Count -ne 4) {
        throw 'Review the Android zone cache overlay for this version of anet.'
    }
    $source = [regex]::Replace($source, '\tif len\(ift\) != 0 \{\n\t\tzoneCache\.update\(ift, true\)\n\t\tzoneCacheX\.update\(ift, true\)\n\t\}\n', '')
    $source = [regex]::Replace($source, '(?ms)^// An ipv6ZoneCache .*?(?=^// If the ifindex)', '')
    $source = $source.Replace("`t`"sync`"`n", '').Replace("`t`"time`"`n", '')
    $buildDir = New-Item -ItemType Directory -Path (Join-Path ([IO.Path]::GetTempPath()) ('linkdesk-android-' + [guid]::NewGuid().ToString('N')))
    $patchedDir = Join-Path $buildDir.FullName 'anet'
    Copy-Item -LiteralPath $anetDir -Destination $patchedDir -Recurse
    $patchedSource = Get-Item -LiteralPath (Join-Path $patchedDir 'interface_android.go')
    $patchedSource.IsReadOnly = $false
    [IO.File]::WriteAllText($patchedSource.FullName, $source)
    $modFile = Join-Path $buildDir.FullName 'android.mod'
    Copy-Item -LiteralPath 'go.mod' -Destination $modFile
    Copy-Item -LiteralPath 'go.sum' -Destination (Join-Path $buildDir.FullName 'android.sum')
    & $Go mod edit "-modfile=$modFile" "-replace=github.com/wlynxg/anet=$patchedDir"
    if ($LASTEXITCODE -ne 0) { throw 'Could not configure the Android network dependency.' }
    $env:GOOS = 'android'
    $env:CGO_ENABLED = '1'
    $env:CC = $clang
    foreach ($abi in $targets.Keys) {
        $env:GOARCH, $target = $targets[$abi]
        $env:CGO_CFLAGS = "--target=$target"
        $env:CGO_LDFLAGS = "--target=$target"
        $outputDir = Join-Path $destination $abi
        New-Item -ItemType Directory -Path $outputDir -Force | Out-Null
        & $Go build "-modfile=$modFile" -trimpath -buildmode=c-shared -o (Join-Path $outputDir 'liblinkdesk_direct.so') .
        if ($LASTEXITCODE -ne 0) { throw "LinkDesk Android direct build failed for $abi." }
    }
} finally {
    foreach ($name in $saved.Keys) {
        [Environment]::SetEnvironmentVariable($name, $saved[$name])
    }
    Pop-Location
}
