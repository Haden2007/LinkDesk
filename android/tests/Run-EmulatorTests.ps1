param(
    [Parameter(Mandatory = $true)]
    [ValidatePattern('^emulator-[0-9]+$')]
    [string]$Serial,
    [Parameter(Mandatory = $true)]
    [ValidatePattern('^[a-zA-Z0-9_.-]+$')]
    [string]$AvdName,
    [string]$Sdk = $env:ANDROID_SDK_ROOT,
    [string]$PreviousApk
)
$ErrorActionPreference = 'Stop'
if (!$Sdk) { $Sdk = $env:ANDROID_HOME }
if (!$Sdk) { throw 'Set ANDROID_SDK_ROOT.' }
$adb = Join-Path $Sdk 'platform-tools/adb.exe'
$android = Split-Path -Parent $PSScriptRoot
$output = Join-Path $android 'app/build/outputs/apk'
$apk = Join-Path $output 'nonRoot/debug/app-nonRoot-debug.apk'
$smoke = Join-Path $output 'androidTest/nonRoot/debug/app-nonRoot-debug-androidTest.apk'
$pkg = 'app.linkdesk.remote.debug'

function Invoke-LinkDeskTestAdb {
    $response = & $adb -s $Serial @args
    if ($LASTEXITCODE -ne 0) { throw "Emulator command failed ($LASTEXITCODE). $response" }
    return $response
}

foreach ($path in $adb, $apk, $smoke) {
    if (!(Test-Path -LiteralPath $path -PathType Leaf)) { throw "Missing file $path" }
}
$name = @(Invoke-LinkDeskTestAdb emu avd name | ForEach-Object { $_.Trim() })
if ($name -cnotcontains $AvdName) { throw 'The named test AVD is not running on this emulator port.' }
$hardware = (Invoke-LinkDeskTestAdb shell getprop ro.hardware).Trim()
if ($hardware -notin 'ranchu', 'goldfish') { throw 'Use a disposable Android emulator.' }
if ((Invoke-LinkDeskTestAdb shell settings get global airplane_mode_on).Trim() -ne '1' -or
    (Invoke-LinkDeskTestAdb shell settings get global wifi_on).Trim() -eq '1') {
    throw 'Run on a disposable offline AVD with airplane mode enabled and Wi-Fi disabled.'
}
if ($PreviousApk) {
    if (Invoke-LinkDeskTestAdb shell pm list packages $pkg | Select-String -Pattern '^package:app\.linkdesk\.remote\.debug$') {
        throw 'Use a fresh test AVD for the upgrade test. No installed app was removed.'
    }
    $previous = (Resolve-Path -LiteralPath $PreviousApk).Path
    Invoke-LinkDeskTestAdb install $previous
    Invoke-LinkDeskTestAdb shell run-as $pkg touch files-retained-smoke
}
Invoke-LinkDeskTestAdb install -r $apk
if ($PreviousApk) {
    Invoke-LinkDeskTestAdb shell run-as $pkg test -f files-retained-smoke
    Write-Host 'PASS app data preserved across install -r'
}
Invoke-LinkDeskTestAdb shell dumpsys package $pkg | Select-String -Pattern 'versionName=|versionCode=|android.permission.(RECORD_AUDIO|CAMERA): granted='
Invoke-LinkDeskTestAdb install -r $smoke
$result = Invoke-LinkDeskTestAdb shell am instrument -w "$pkg.test/com.limelight.LinkDeskSmokeRunner"
$result
if (!($result | Select-String -Pattern 'PASS offline JNI') -or
    ($result | Select-String -Pattern 'FAIL|INSTRUMENTATION_ABORTED')) {
    throw 'Android instrumentation failed.'
}
