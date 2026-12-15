param(
    [Parameter(Mandatory)][string]$Studio,
    [Parameter(Mandatory)][string]$DiagnosticProject,
    [Parameter(Mandatory)][string]$OutputDirectory,
    [ValidateRange(1,9999)][int]$Revision = 1
)
$ErrorActionPreference = 'Stop'
$src = (Resolve-Path -LiteralPath $DiagnosticProject).Path
$app = (Get-Content -LiteralPath "$src\AppScope\app.json5" -Raw -Encoding UTF8 | ConvertFrom-Json).app
if ($app.bundleName -cne 'com.linkdesk.icediag') { throw 'Expected the dedicated LinkDeskIceProbe signing project.' }
$out = (New-Item -ItemType Directory -Force -Path $OutputDirectory).FullName
$temp = Join-Path $out ('lab-' + [guid]::NewGuid().ToString('N'))
$env:DEVECO_SDK_HOME = "$Studio\sdk"
$env:JAVA_HOME = "$Studio\jbr"
$env:Path = "$Studio\tools\node;$Studio\tools\ohpm\bin;$env:JAVA_HOME\bin;$env:Path"
$utf8 = [System.Text.UTF8Encoding]::new($false)
$ets = "$temp\entry\src\main\ets"
New-Item -ItemType Directory -Path "$ets\entryability","$ets\pages","$temp\hvigor" -Force | Out-Null
try {
    # Only the separate diagnostic identity. Never read another application's code or assets.
    foreach ($file in 'build-profile.json5','entry\build-profile.json5','hvigor\hvigor-config.json5') {
        Copy-Item -LiteralPath "$src\$file" -Destination "$temp\$file"
    }
    foreach ($file in 'hvigorfile.ts','entry\hvigorfile.ts') {
        Copy-Item -LiteralPath "$PSScriptRoot\..\..\harmonyos\$file" -Destination "$temp\$file"
    }
    [IO.File]::WriteAllText("$temp\oh-package.json5",'{"modelVersion":"26.0.0","dependencies":{}}',$utf8)
    [IO.File]::WriteAllText("$temp\entry\oh-package.json5",'{"name":"entry","version":"1.0.0","dependencies":{}}',$utf8)
    $res = "$temp\entry\src\main\resources\base"
    New-Item -ItemType Directory -Path "$res\profile","$res\element","$temp\AppScope\resources\base\element" -Force | Out-Null
    foreach ($prefix in 'AppScope','entry\src\main') {
        $media = "$prefix\resources\base\media"
        New-Item -ItemType Directory -Path "$temp\$media" -Force | Out-Null
        foreach ($icon in 'background.png','foreground.png','layered_image.json') {
            Copy-Item -LiteralPath "$src\$media\$icon" -Destination "$temp\$media\$icon"
        }
    }
    $app.versionCode = 1000000 + $Revision
    $app.versionName = "1.0.$Revision"
    [IO.File]::WriteAllText("$temp\AppScope\app.json5",(@{app=$app} | ConvertTo-Json -Depth 6),$utf8)
    [IO.File]::WriteAllText("$temp\AppScope\resources\base\element\string.json",'{"string":[{"name":"app_name","value":"LinkDesk Lab"}]}',$utf8)
    [IO.File]::WriteAllText("$res\profile\main_pages.json",'{"src":["pages/Index"]}',$utf8)
    [IO.File]::WriteAllText("$res\element\color.json",'{"color":[{"name":"start","value":"#FFFFFF"}]}',$utf8)
    [IO.File]::WriteAllText("$temp\entry\src\main\module.json5",@'
{"module":{"name":"entry","type":"entry","mainElement":"EntryAbility","deviceTypes":["phone","tablet"],
"deliveryWithInstall":true,"installationFree":false,"pages":"$profile:main_pages",
"requestPermissions":[{"name":"ohos.permission.INTERNET"},{"name":"ohos.permission.GET_NETWORK_INFO"}],
"abilities":[{"name":"EntryAbility","srcEntry":"./ets/entryability/EntryAbility.ets","icon":"$media:layered_image",
"label":"$string:app_name","startWindowIcon":"$media:foreground","startWindowBackground":"$color:start","exported":true,
"skills":[{"entities":["entity.system.home"],"actions":["action.system.home"]}]}]}}
'@,$utf8)
    Copy-Item -LiteralPath "$PSScriptRoot\EntryAbility.ets" -Destination "$ets\entryability"
    Copy-Item -LiteralPath "$PSScriptRoot\Index.ets" -Destination "$ets\pages"
    Push-Location -LiteralPath $temp
    try {
        & "$Studio\tools\node\node.exe" "$Studio\tools\hvigor\bin\hvigorw.js" --mode module -p module=entry@default -p product=default -p buildMode=debug assembleHap --no-daemon
        if ($LASTEXITCODE -ne 0) { throw 'Diagnostic HAP build failed.' }
        $hap = "$out\LinkDeskLab-$Revision.hap"
        Copy-Item -LiteralPath "$temp\entry\build\default\outputs\default\entry-default-signed.hap" -Destination $hap
        Get-FileHash -LiteralPath $hap
    } finally { Pop-Location }
} finally {
    if (Test-Path -LiteralPath "$temp\build-profile.json5") { Remove-Item -LiteralPath "$temp\build-profile.json5" -Force }
    if ((Resolve-Path -LiteralPath $temp).Path -eq $temp -and (Split-Path -Parent $temp) -eq $out -and (Split-Path -Leaf $temp) -match '^lab-[a-f0-9]{32}$') {
        Remove-Item -LiteralPath $temp -Recurse -Force
    }
}
