param(
    [Parameter(Mandatory)][string]$Ndk,
    [Parameter(Mandatory)][string]$Output,
    [ValidateSet('arm64-v8a','x86_64','armeabi-v7a','x86')]
    [string[]]$Abi = @('arm64-v8a','x86_64','armeabi-v7a','x86')
)

$ErrorActionPreference = 'Stop'
$bin = Join-Path (Resolve-Path -LiteralPath $Ndk).Path 'toolchains\llvm\prebuilt\windows-x86_64\bin'
$manifest = Join-Path (Split-Path -Parent $PSScriptRoot) 'tools\iroh\Cargo.toml'
$destination = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Output)
$targets = @{
    'arm64-v8a' = 'aarch64-linux-android'
    'x86_64' = 'x86_64-linux-android'
    'armeabi-v7a' = 'armv7-linux-androideabi'
    'x86' = 'i686-linux-android'
}

# The packet transport is a PIE launched over private pipes. Android extracts
# lib*.so from the APK's ABI folder into the app's read-only nativeLibraryDir.
$saved = @{}
try {
    $argsBuild = @('build','--manifest-path',$manifest,'--bin','linkdesk-iroh','--locked','--release')
    foreach ($name in $Abi) {
        $target = $targets[$name]
        $tag = $target.Replace('-', '_')
        $prefix = 'CARGO_TARGET_' + $tag.ToUpperInvariant()
        $arch = $target.Replace('armv7-', 'armv7a-') + '21'
        $vars = @{
            "${prefix}_LINKER" = "$bin\clang.exe"
            "${prefix}_RUSTFLAGS" = "-C link-arg=--target=$arch -C link-arg=-Wl,-z,max-page-size=16384"
            "CC_$tag" = "$bin\clang.exe"
            "CFLAGS_$tag" = "--target=$arch"
            "AR_$tag" = "$bin\llvm-ar.exe"
        }
        foreach ($key in $vars.Keys) {
            $saved[$key] = [Environment]::GetEnvironmentVariable($key)
            [Environment]::SetEnvironmentVariable($key, $vars[$key])
        }
        $argsBuild += @('--target', $target)
    }
    & cargo @argsBuild
    if ($LASTEXITCODE) { throw 'Android packet transport build failed.' }
    $metadata = & cargo metadata --no-deps --locked --format-version 1 --manifest-path $manifest | ConvertFrom-Json
    if ($LASTEXITCODE) { throw 'Could not locate cargo output.' }
    foreach ($name in $Abi) {
        $source = Join-Path $metadata.target_directory "$($targets[$name])\release\linkdesk-iroh"
        $headers = & "$bin\llvm-readelf.exe" --program-headers $source
        if ($LASTEXITCODE -or !($headers -match '/system/bin/linker')) { throw "Invalid Android executable for $name." }
        $folder = New-Item -ItemType Directory -Path (Join-Path $destination $name) -Force
        Copy-Item -LiteralPath $source -Destination (Join-Path $folder.FullName 'liblinkdesk_iroh.so')
    }
} finally {
    foreach ($key in $saved.Keys) {
        [Environment]::SetEnvironmentVariable($key, $saved[$key])
    }
}
