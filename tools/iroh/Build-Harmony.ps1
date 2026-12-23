#requires -Version 7.2
param(
    [Parameter(Mandatory)][string]$Studio,
    [Parameter(Mandatory)][string]$Output,
    [string]$TargetDir = (Join-Path $PSScriptRoot '..\..\obj\iroh-ohos')
)
$ErrorActionPreference = 'Stop'
$sdk=(Resolve-Path -LiteralPath "$Studio\sdk\default\openharmony\native").Path
$TargetDir=[IO.Path]::GetFullPath($TargetDir)
$Output=[IO.Path]::GetFullPath($Output)
$arch='aarch64-unknown-linux-ohos'
$library='liblinkdesk_iroh.so'
if (!(Test-Path "$sdk\llvm\bin\clang.exe")) { throw 'HarmonyOS native SDK is missing.' }
if ($arch -notin @(& rustup target list --installed)) { throw "Run rustup target add $arch first." }
$cfg=@{
    CC_aarch64_unknown_linux_ohos="$sdk\llvm\bin\clang.exe"
    AR_aarch64_unknown_linux_ohos="$sdk\llvm\bin\llvm-ar.exe"
    CFLAGS_aarch64_unknown_linux_ohos="--target=aarch64-linux-ohos --sysroot=$sdk\sysroot"
    CARGO_TARGET_AARCH64_UNKNOWN_LINUX_OHOS_LINKER="$sdk\llvm\bin\clang.exe"
    CARGO_ENCODED_RUSTFLAGS=(@('-C','link-arg=--target=aarch64-linux-ohos','-C',"link-arg=--sysroot=$sdk\sysroot") -join [char]31)
}
# cc-rs otherwise splits the SDK path on spaces. Use a private junction for the C flags.
$aliasDir=$null
$prior=@{}
try {
    if ($sdk -match '\s') {
        $aliasDir=Join-Path ([IO.Path]::GetTempPath()) ("ld-sdk-"+[guid]::NewGuid().ToString('N'))
        if ($aliasDir -match '\s') { throw 'Set TEMP to a path without spaces for the native compiler.' }
        New-Item -ItemType Junction -Path $aliasDir -Target $sdk | Out-Null
        $cfg.CFLAGS_aarch64_unknown_linux_ohos="--target=aarch64-linux-ohos --sysroot=$aliasDir\sysroot"
    }
    foreach ($key in $cfg.Keys) {
        $prior[$key]=[Environment]::GetEnvironmentVariable($key)
        [Environment]::SetEnvironmentVariable($key,$cfg[$key])
    }
    & cargo build --lib --release --locked --target $arch --manifest-path "$PSScriptRoot\Cargo.toml" --target-dir $TargetDir
    if ($LASTEXITCODE) { throw 'HarmonyOS iroh build failed.' }
    $so=Join-Path $TargetDir "$arch\release\$library"
    $meta=& "$sdk\llvm\bin\llvm-readelf.exe" -d $so | Out-String
    if ($LASTEXITCODE -or $meta -notmatch 'SONAME.*\[liblinkdesk_iroh\.so\]' -or $meta -match 'NEEDED.*[/\\]') {
        throw 'Invalid HarmonyOS SONAME or dependency.'
    }
    New-Item -ItemType Directory -Path $Output -Force | Out-Null
    Copy-Item -LiteralPath $so -Destination (Join-Path $Output $library) -Force
} finally {
    foreach ($key in $prior.Keys) { [Environment]::SetEnvironmentVariable($key,$prior[$key]) }
    if ($aliasDir -and (Get-Item -LiteralPath $aliasDir -ErrorAction SilentlyContinue).LinkType -eq 'Junction') {
        [IO.Directory]::Delete($aliasDir)
    }
}
