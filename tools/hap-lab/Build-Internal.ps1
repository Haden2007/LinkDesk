#requires -Version 7.2
param(
    [Parameter(Mandatory)][string]$Studio,
    [Parameter(Mandatory)][string]$Stage,
    [ValidateRange(160,299)][int]$Code = 160,
    [string]$ReviewNative,
    [switch]$Iroh,
    [switch]$VideoLab
)
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path -LiteralPath "$PSScriptRoot\..\..\harmonyos").Path
if (Test-Path -LiteralPath $Stage) { throw 'Use a new local staging directory.' }
if ($Stage -notmatch '^[A-Za-z]:\\[A-Za-z0-9_\\-]+$') { throw 'Use a short, ASCII-only local path.' }
$app = Get-Content -LiteralPath "$root\AppScope\app.json5" -Raw -Encoding utf8 | ConvertFrom-Json
if ($app.app.bundleName -cne 'com.linkdesk.remote' -or $Code -le $app.app.versionCode) { throw 'Check bundle and build number.' }
if (Select-String -LiteralPath "$root\build-profile.json5" -Pattern 'signingConfigs|storePassword') {
    throw 'Start from the unsigned LinkDesk source tree.'
}
$env:DEVECO_SDK_HOME = "$Studio\sdk"
$env:JAVA_HOME = "$Studio\jbr"
$env:Path = "$Studio\tools\node;$Studio\tools\ohpm\bin;$env:JAVA_HOME\bin;$env:Path"
New-Item -ItemType Directory -Path "$Stage\entry\src","$Stage\hvigor","$Stage\entry\libs\arm64-v8a" | Out-Null
foreach ($file in 'hvigorfile.ts','build-profile.json5','oh-package.json5','oh-package-lock.json5',
    'hvigor\hvigor-config.json5','entry\build-profile.json5','entry\hvigorfile.ts','entry\oh-package.json5',
    'entry\obfuscation-rules.txt') {
    Copy-Item -LiteralPath "$root\$file" -Destination "$Stage\$file"
}
$nativeRoot = if ($ReviewNative) { $ReviewNative } else { $root }
$native = "$nativeRoot\entry\libs\arm64-v8a"
if ($Iroh) {
    & "$PSScriptRoot\..\iroh\Build-Harmony.ps1" -Studio $Studio -Output "$Stage\entry\libs\arm64-v8a"
}
foreach ($ext in 'so','h') {
    Copy-Item -LiteralPath "$native\liblinkdesk_direct.$ext" -Destination "$Stage\entry\libs\arm64-v8a"
}
Copy-Item -LiteralPath "$root\AppScope" -Destination $Stage -Recurse
Copy-Item -LiteralPath "$root\entry\src\main" -Destination "$Stage\entry\src" -Recurse
$app.app.versionCode = $Code
$app.app.versionName = "0.1.$($Code - 100)"
$app.app.buildVersion = $app.app.versionName
$app | ConvertTo-Json -Depth 10 | Set-Content -LiteralPath "$Stage\AppScope\app.json5" -Encoding utf8
$main = "$Stage\entry\src\main"
$routes = "$main\resources\base\profile\main_pages.json"
$pages = Get-Content -LiteralPath $routes -Raw -Encoding utf8 | ConvertFrom-Json
$pages.src += 'pages/LocalCheckPage'
if ($ReviewNative) {
    if ($Code -lt 162) { throw 'Review builds start at 162.' }
    if (!(Select-String -LiteralPath "$native\liblinkdesk_direct.h" -Pattern 'LDHapReview')) {
        throw 'Rebuild the native review library first.'
    }
    $pages.src += 'pages/ReviewPage'
    Copy-Item -LiteralPath "$PSScriptRoot\ReviewPage.ets" -Destination "$main\ets\pages"
    Add-Content -LiteralPath "$main\cpp\CMakeLists.txt" -Value "`ntarget_compile_definitions(moonbridge PRIVATE LINKDESK_HAP_REVIEW)"
    $types = "$main\cpp\types\libmoonbridge\Index.d.ts"
    (Get-Content -LiteralPath $types -Raw).Replace('export interface MoonBridgeModule {', "export interface MoonBridgeModule {`n  hapReview(op: number, value: string): string;") |
        Set-Content -LiteralPath $types -Encoding utf8
}
$hasLab = Select-String -LiteralPath "$Stage\entry\libs\arm64-v8a\liblinkdesk_direct.h" -Pattern 'LDVideoLab' -Quiet
if ($hasLab -ne [bool]$VideoLab) { throw 'Diagnostic library and VideoLab option must match.' }
if ($VideoLab) {
    $pages.src += 'pages/VideoLabPage'
    Copy-Item -LiteralPath "$PSScriptRoot\..\video-lab\Tablet.ets" -Destination "$main\ets\pages\VideoLabPage.ets"
    Add-Content -LiteralPath "$main\cpp\CMakeLists.txt" -Value "`ntarget_compile_definitions(moonbridge PRIVATE LINKDESK_VIDEO_LAB)"
    $types = "$main\cpp\types\libmoonbridge\Index.d.ts"
    (Get-Content -LiteralPath $types -Raw).Replace('export interface MoonBridgeModule {', "export interface MoonBridgeModule {`n  probe(command: number, network: number): string;") |
        Set-Content -LiteralPath $types -Encoding utf8
    $index = "$main\ets\pages\Index.ets"
    $body = Get-Content -LiteralPath $index -Raw -Encoding utf8
    $button = "Button('诊断').fontSize(12)"
    if ($body.Split($button, [StringSplitOptions]::None).Length -ne 2) { throw 'Check video test button location.' }
    $body.Replace($button, "Button('传输测试').fontSize(12).height(30).onClick(() => { router.pushUrl({ url: 'pages/VideoLabPage' }); })`n      $button") |
        Set-Content -LiteralPath $index -Encoding utf8
}
$pages | ConvertTo-Json -Depth 10 | Set-Content -LiteralPath $routes -Encoding utf8
$settings = "$main\ets\pages\SettingsPage.ets"
$body = Get-Content -LiteralPath $settings -Raw -Encoding utf8
$anchor = 'if (this.devMode) {'
if ($body.Split($anchor, [StringSplitOptions]::None).Length -ne 2) { throw 'Check developer settings insertion point.' }
$replacement = @'
if (this.devMode) {
            Button('本机无线调试连接检查')
              .width('100%')
              .onClick(() => {
                router.pushUrl({ url: 'pages/LocalCheckPage' }).catch(() => {
                  promptAction.showToast({ message: '无法打开本机检查' });
                });
              })
'@
if ($ReviewNative) {
    $replacement += @'

            Button('确认电脑安装请求')
              .width('100%')
              .onClick(() => {
                router.pushUrl({ url: 'pages/ReviewPage' }).catch(() => {
                  promptAction.showToast({ message: '无法打开安装确认' });
                });
              })
'@
}
$body.Replace($anchor, $replacement) | Set-Content -LiteralPath $settings -Encoding utf8
(Get-Content -LiteralPath "$PSScriptRoot\Index.ets" -Raw -Encoding utf8).Replace('struct Index {','struct LocalCheckPage {') |
    Set-Content -LiteralPath "$main\ets\pages\LocalCheckPage.ets" -Encoding utf8
Push-Location -LiteralPath $Stage
try {
    & "$Studio\tools\ohpm\bin\ohpm.bat" install
    if ($LASTEXITCODE -ne 0) { throw 'Failed to prepare HarmonyOS dependencies.' }
    & "$Studio\tools\node\node.exe" "$Studio\tools\hvigor\bin\hvigorw.js" --mode project -p product=default -p buildMode=release assembleApp --no-daemon
    if ($LASTEXITCODE -ne 0) { throw 'Internal LinkDesk build failed.' }
    $apps = @(Get-ChildItem -Path "$Stage\build\outputs" -File -Recurse -Filter '*-unsigned.app')
    if ($apps.Count -ne 1) { throw 'Expected one unsigned internal APP.' }
    $client = Join-Path $Stage 'entry\build\default\outputs\default\entry-default-unsigned.hap'
    & "$PSScriptRoot\..\voice\Test-HapVoice.ps1" -Studio $Studio -Hap $client -ExpectedCode $Code
    Get-FileHash -LiteralPath $apps[0].FullName
} finally { Pop-Location }
