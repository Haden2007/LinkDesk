#requires -Version 7.2
# Validate the final, packaged binaries. Neither the app nor an audio device is opened.
param(
    [Parameter(Mandatory)][string]$Studio,
    [Parameter(Mandatory)][string]$Hap,
    [Parameter(Mandatory)][int]$ExpectedCode,
    [switch]$Synthetic
)
$ErrorActionPreference = 'Stop'
$nm = Join-Path $Studio 'sdk\default\openharmony\native\llvm\bin\llvm-nm.exe'
$source = (Resolve-Path -LiteralPath $Hap).Path
$initial = (Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash
$archive = [IO.Compression.ZipFile]::OpenRead($source)
function Get-LinkDeskLibrarySymbols([string]$Name) {
    $entries = @($archive.Entries | Where-Object FullName -CEQ "libs/arm64-v8a/$Name")
    if ($entries.Count -ne 1) { throw "Expected one arm64 copy of $Name" }
    $file = [IO.Path]::GetTempFileName()
    try {
        [IO.Compression.ZipFileExtensions]::ExtractToFile($entries[0],$file,$true)
        $output = & $nm -D $file
        if ($LASTEXITCODE) { throw "Unable to inspect the symbols of $Name" }
        return ($output -join [Environment]::NewLine)
    } finally {
        # Also clean our own temporary file during an installer's -WhatIf.
        [IO.File]::Delete($file)
    }
}
try {
    $reader = [IO.StreamReader]::new($archive.GetEntry('module.json').Open())
    try { $metadata = $reader.ReadToEnd() | ConvertFrom-Json } finally { $reader.Dispose() }
    if ($metadata.app.bundleName -cne 'com.linkdesk.remote' -or $metadata.app.versionCode -ne $ExpectedCode) {
        throw 'Incorrect LinkDesk test package.'
    }
    $mic = @($metadata.module.requestPermissions | Where-Object name -CEQ 'ohos.permission.MICROPHONE')
    $bridge = Get-LinkDeskLibrarySymbols 'libmoonbridge.so'
    $direct = Get-LinkDeskLibrarySymbols 'liblinkdesk_direct.so'
    $voiceExports = 5
    if ($ExpectedCode -ge 201) {
        foreach ($operation in 'LDTalkStart','LDVoiceChallenge','LDVoiceProof') {
            if ($bridge -cnotmatch "(?m)\s[Uw]\s$operation\s*$" -or
                $direct -cnotmatch "(?m)\sT\s$operation\s*$") {
                throw "Missing paired voice operation $operation"
            }
            $voiceExports++
        }
    }
    foreach ($operation in 'Start','Stop','Read','Write','State') {
        if ($bridge -cnotmatch "(?m)\s[Uw]\sLDVoice$operation\s*$" -or
            $direct -cnotmatch "(?m)\sT\sLDVoice$operation\s*$") {
            throw "Missing packaged voice transport operation $operation"
        }
    }
    if ($Synthetic) {
        if ($mic.Count -ne 0 -or $bridge -cmatch 'OH_AudioCapturer') {
            throw 'The signed test fixture unexpectedly requests microphone access or imports a capturer.'
        }
    } else {
        if ($mic.Count -ne 1 -or !$mic[0].reason -or $mic[0].usedScene.when -cne 'inuse' -or
            ($mic[0].usedScene.abilities -join ',') -cne 'EntryAbility') {
            throw 'Expected a foreground microphone permission for EntryAbility only.'
        }
        foreach ($operation in 'Start','Stop','Release') {
            if ($bridge -cnotmatch "(?m)\sU\sOH_AudioCapturer_$operation\s*$") {
                throw "Missing production capturer operation $operation"
            }
        }
    }
} finally {
    $archive.Dispose()
}
if ($initial -cne (Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash) {
    throw 'HAP changed during inspection.'
}
[pscustomobject]@{
    Version=$metadata.app.versionName
    Code=$ExpectedCode
    Synthetic=$Synthetic.IsPresent
    MicrophoneInUseOnly=(!$Synthetic)
    VoiceExports=$voiceExports
    SHA256=$initial
}
