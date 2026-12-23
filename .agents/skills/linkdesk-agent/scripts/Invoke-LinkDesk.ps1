#requires -Version 7.2
param(
    [Parameter(Mandatory,Position=0)][ValidateSet('status','observe','click','scroll','key')][string]$Op,
    [string]$Frame, [int]$X = -1, [int]$Y = -1,
    [ValidateRange(-5,5)][int]$Steps = 0,
    [ValidateSet('Tab','Enter','Escape','Space','Left','Up','Right','Down')][string]$Key,
    [string]$Image
)
$ErrorActionPreference = 'Stop'
$clients = @(Get-Process -Name LinkDesk -ErrorAction SilentlyContinue |
    Where-Object { $_.SessionId -eq [Diagnostics.Process]::GetCurrentProcess().SessionId -and
        $_.Path -eq (Join-Path $env:ProgramFiles 'LinkDesk\LinkDesk.exe') })
if ($clients.Count -ne 1) { throw 'Expected one installed LinkDesk controller in this Windows session.' }
if ($Op -eq 'observe' -and (!$Image -or [IO.Path]::GetExtension($Image) -ine '.png' -or
    ![IO.Path]::IsPathFullyQualified($Image) -or $Image.StartsWith('\\'))) { throw 'Provide a new local absolute PNG path.' }
$pipe = [IO.Pipes.NamedPipeClientStream]::new('.', "LinkDesk.Agent.v1.$($clients[0].Id)",
    [IO.Pipes.PipeDirection]::InOut, [IO.Pipes.PipeOptions]::Asynchronous -bor [IO.Pipes.PipeOptions]::CurrentUserOnly,
    [Security.Principal.TokenImpersonationLevel]::Identification)
try {
    try { $pipe.Connect(1200) } catch { throw 'No active AI session. Check the LinkDesk tray menu.' }
    $request = @{op=$Op.ToLowerInvariant();frame=$Frame;x=$X;y=$Y;steps=$Steps;key=$Key}|ConvertTo-Json -Compress
    $encoded = [Text.Encoding]::UTF8.GetBytes($request + [Environment]::NewLine)
    $pipe.Write($encoded, 0, $encoded.Length)
    $reader = [IO.StreamReader]::new($pipe)
    $raw = $reader.ReadLineAsync().WaitAsync([TimeSpan]::FromSeconds(8)).GetAwaiter().GetResult()
    if (!$raw) { throw 'Session closed.' }
    $result = ConvertFrom-Json -InputObject $raw
    if ($result.png) {
        $file = [IO.File]::Open($Image, 'CreateNew', 'Write', 'None')
        try { $file.Write([Convert]::FromBase64String($result.png)) } finally { $file.Dispose() }
        $result.PSObject.Properties.Remove('png')
        $result|Add-Member -NotePropertyName image -NotePropertyValue $Image
    }
    $result|ConvertTo-Json -Compress
} finally { $pipe.Dispose() }
