#requires -Version 7.2
# The real local pipe and authorization logic run with an in-memory surface.
# No Win32 capture, keyboard state, tray, local desktop or remote host access.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$dir = Join-Path $root ('obj\agent-check-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $dir | Out-Null
Copy-Item -LiteralPath "$root\AgentSession.cs" -Destination $dir
Copy-Item -LiteralPath "$PSScriptRoot\PermissionChecks.cs.txt" -Destination "$dir\Program.cs"
@'
<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>net10.0-windows</TargetFramework>
    <UseWindowsForms>true</UseWindowsForms>
    <OutputType>Exe</OutputType>
    <DisableWinExeOutputInference>true</DisableWinExeOutputInference>
    <Nullable>enable</Nullable>
    <ImplicitUsings>enable</ImplicitUsings>
    <TreatWarningsAsErrors>true</TreatWarningsAsErrors>
  </PropertyGroup>
</Project>
'@ | Set-Content "$dir\Fixture.csproj" -Encoding utf8
& dotnet run --project "$dir\Fixture.csproj" -c Release
if ($LASTEXITCODE) { throw 'LinkDesk agent permission checks failed.' }
