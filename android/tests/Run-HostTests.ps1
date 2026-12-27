param(
    [string]$Sdk = $env:ANDROID_SDK_ROOT,
    [string]$Jdk = $env:JAVA_HOME,
    [string]$QrLibs = $env:LINKDESK_QR_LIBS,
    [string]$Variant = 'nonRootDebug'
)
$ErrorActionPreference = 'Stop'
if (!$Sdk) { $Sdk = $env:ANDROID_HOME }
if (!$Jdk -or !$Sdk) { throw 'Set JAVA_HOME and ANDROID_SDK_ROOT before running the tests.' }
$android = Split-Path -Parent $PSScriptRoot
$variantName = $Variant.Substring(0, 1).ToUpperInvariant() + $Variant.Substring(1)
$classes = Join-Path $android "app/build/intermediates/javac/$Variant/compile${variantName}JavaWithJavac/classes"
$platform = Join-Path $Sdk 'platforms/android-37.0/android.jar'
if (!(Test-Path -LiteralPath (Join-Path $classes 'com/limelight/nvstream/NvConnection.class'))) {
    throw "Run :app:compile${variantName}JavaWithJavac or assemble the APK first."
}
# Run the production classes against an in-process input recorder and generated
# PCM. This test cannot open a host connection, record or play real audio.
$output = Join-Path $android 'build/session-tests'
New-Item -ItemType Directory -Path $output -Force | Out-Null
$sources = (Get-ChildItem -LiteralPath "$PSScriptRoot/host" -Filter '*.java' -Recurse).FullName
$classpath = "$classes;$platform"
$tests = @('SessionInputTest', 'VoiceSessionTest', 'com.limelight.binding.audio.DesktopVoiceFilterTest',
    'com.limelight.CallDeviceRouteTest', 'com.limelight.preferences.ResolutionTest',
    'com.limelight.nvstream.NativeStreamTest', 'com.limelight.ClipboardTest',
    'com.limelight.utils.DirectRoutesTest', 'com.limelight.utils.VoiceProofTest', 'com.limelight.FixedPresenceTest',
    'com.limelight.InvitationRequestTest', 'com.limelight.nvstream.http.DirectHttpSessionTest')
if ($QrLibs) {
    # The scanner Activity references classes from both Android libraries.
    # Load only the same pinned dependencies accepted by app/build.gradle.
    $scanner = Join-Path $QrLibs 'zxing-android-embedded-4.3.0.aar'
    $zxing = Join-Path $QrLibs 'core-3.5.3.jar'
    $gradle = Get-Content -LiteralPath "$android/app/build.gradle" -Raw -Encoding UTF8
    foreach ($artifact in $scanner, $zxing) {
        $name = [IO.Path]::GetFileName($artifact)
        $hash = (Get-FileHash -LiteralPath $artifact -Algorithm SHA256).Hash.ToLowerInvariant()
        if (!$gradle.Contains("'$name': '$hash'")) { throw "Unexpected scanner dependency $name" }
    }
    $scannerJar = Join-Path $output 'zxing-scanner.jar'
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $aar = [IO.Compression.ZipFile]::OpenRead($scanner)
    try { [IO.Compression.ZipFileExtensions]::ExtractToFile($aar.GetEntry('classes.jar'), $scannerJar, $true) }
    finally { $aar.Dispose() }
    $classpath += ";$scannerJar;$zxing"
    $tests += 'com.limelight.InvitationCodeTest'
} else {
    Write-Host 'QR host cases skipped. Set LINKDESK_QR_LIBS to include scanner dependencies.'
}
& "$Jdk/bin/javac.exe" -J-Xmx96m -J-XX:+UseSerialGC -J-XX:ActiveProcessorCount=2 -encoding UTF-8 -cp $classpath -d $output $sources
if ($LASTEXITCODE -ne 0) { throw "Host test compilation failed ($LASTEXITCODE)." }
foreach ($test in $tests) {
    & "$Jdk/bin/java.exe" -Xmx48m -XX:+UseSerialGC -XX:ActiveProcessorCount=2 -ea -cp "$output;$classpath" $test
    if ($LASTEXITCODE -ne 0) { throw "$test failed ($LASTEXITCODE)." }
}
