# Run via Remote Control's encrypted exec stream only. Never redirect its stdout to a log.
$ErrorActionPreference = 'Stop'
$kind = '__MODE__'
$marker = '__MARKER__'
if ($kind -notin 'ice','iroh' -or $marker -notmatch '^[0-9a-f]{32}$') { throw 'Use compare_remote.py' }
function Get-LinkDeskCompareBase {
    $selector = Join-Path $env:ProgramFiles 'LinkDesk\host\linkdesk-stream.port'
    try { $file = [IO.File]::OpenRead($selector) }
    catch [IO.FileNotFoundException] { return 47989 }
    catch [IO.DirectoryNotFoundException] { return 47989 }
    try {
        $bytes = [byte[]]::new(5)
        if ($file.Read($bytes, 0, 5) -ne 5 -or $file.ReadByte() -ne -1) { throw 'Invalid host stream selector' }
        $value = [Text.Encoding]::ASCII.GetString($bytes)
        if ($value -cnotin '47989','42989','40989','31989','29989') { throw 'Invalid host stream selector' }
        return [int]$value
    } finally { $file.Dispose() }
}
$serviceBase = Get-LinkDeskCompareBase
$done = Join-Path $env:TEMP "ld-comparison-$marker.stop"
$xml = [xml](& curl.exe -fsS --max-time 4 --noproxy '*' "http://127.0.0.1:$serviceBase/serverinfo?uniqueid=0")
if (!$xml.root.uniqueid) { throw 'Host not ready' }
$sha = [Security.Cryptography.SHA256]::Create()
$device = [BitConverter]::ToString($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($xml.root.uniqueid))).Replace('-','')
$app = if ($kind -eq 'ice') {'LinkDeskDirect.exe'} else {'LinkDeskIroh.exe'}
$role = if ($kind -eq 'ice') {'host6-local'} else {'host'}
$env:LINKDESK_SIGNAL_URL = 'https://linkdesk-fixed-haden2007.pages.dev'
$p = New-Object Diagnostics.Process
$p.StartInfo.FileName = Join-Path $env:ProgramFiles "LinkDesk\direct\$app"
$p.StartInfo.Arguments = $role
$p.StartInfo.UseShellExecute = $false
$p.StartInfo.CreateNoWindow = $true
$p.StartInfo.RedirectStandardInput = $true
$p.StartInfo.RedirectStandardOutput = $true
$udp = New-Object Net.Sockets.UdpClient
$udp.ExclusiveAddressUse = $true
$ep = [Net.IPEndPoint]::new([Net.IPAddress]::Loopback, ($serviceBase + 13))
$udp.Client.Bind($ep)
$sentLoad = $false
$watch = [Diagnostics.Stopwatch]::StartNew()
try {
    [void]$p.Start()
    $line = $p.StandardOutput.ReadLineAsync()
    $offered = $false
    while ($watch.Elapsed.TotalSeconds -lt 85 -and !$p.HasExited) {
        if ($line.IsCompleted) {
            if (!$line.Result) { break }
            $msg = $line.Result | ConvertFrom-Json
            if ($msg.State -eq 'offer' -and !$offered) {
                [Console]::WriteLine("offer $device $($watch.ElapsedMilliseconds) $($msg.Value)")
                $offered = $true
            } elseif ($msg.State -in 'connected','waitingNetwork','localOnly','error') {
                [Console]::WriteLine($msg.State)
                if ($msg.State -eq 'error') { break }
            }
            $line = $p.StandardOutput.ReadLineAsync()
        }
        if (Test-Path -LiteralPath $done) { break }
        if ($udp.Client.Poll(20000,[Net.Sockets.SelectMode]::SelectRead)) {
            $data = $udp.Receive([ref]$ep)
            if ($data.Length -lt 33 -or [Text.Encoding]::ASCII.GetString($data,0,32) -cne $marker) { continue }
            if ($data.Length -eq 33 -and $data[32] -eq 255) { break }
            if ($data.Length -in 944,1480) {
                [void]$udp.Send($data,$data.Length,$ep)
            } elseif (!$sentLoad -and $data.Length -eq 33 -and $data[32] -eq 1) {
                # One bounded, numbered train. Only the authenticated test tunnel
                # can receive the data, on the same local socket as its request.
                $sentLoad = $true
                $payload = [byte[]]::new(944)
                [Array]::Copy($data,$payload,32)
                foreach ($batch in 13,26) {
                    $payload[32] = $batch
                    $clock = [Diagnostics.Stopwatch]::StartNew()
                    for ($frame = 0; $frame -lt 300; $frame++) {
                        while ($clock.Elapsed.TotalMilliseconds -lt $frame*1000/60) {
                            [Threading.Thread]::Sleep(1)
                        }
                        for ($j=0; $j -lt $batch; $j++) {
                            $seq = $frame*$batch+$j
                            $payload[33] = $seq -band 255
                            $payload[34] = $seq -shr 8
                            [void]$udp.Send($payload,$payload.Length,$ep)
                        }
                    }
                    [Console]::WriteLine("train $batch $($clock.ElapsedMilliseconds)")
                    [Threading.Thread]::Sleep(600)
                }
            }
        }
    }
} finally {
    $udp.Close()
    $p.StandardInput.Close()
    if (!$p.WaitForExit(5000)) { $p.Kill(); $p.WaitForExit() }
    $p.Dispose()
    if (Test-Path -LiteralPath $done) { Remove-Item -LiteralPath $done }
}
