#requires -Version 7.2
# A separate console harness, no UI, service changes, probes or user profile.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$work = Join-Path $root 'obj\host-route-tests'
New-Item -Path $work -ItemType Directory -Force | Out-Null
Copy-Item -LiteralPath "$root\HostRoute.cs" -Destination "$work\HostRoute.cs" -Force
@'
<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <OutputType>Exe</OutputType>
    <TargetFramework>net10.0</TargetFramework>
    <ImplicitUsings>enable</ImplicitUsings>
    <Nullable>enable</Nullable>
    <NuGetAudit>false</NuGetAudit>
  </PropertyGroup>
</Project>
'@ | Set-Content -LiteralPath "$work\HostRouteCheck.csproj" -Encoding utf8
@'
using System.Net;
using LinkDesk;
int count = 0;
void Check(bool ok)
{
    if (!ok) throw new Exception($"Failed assertion {count + 1}");
    count++;
}
var marker = Path.Combine(AppContext.BaseDirectory, $"route-{Guid.NewGuid():N}");
try
{
    Check(HostRoute.ReadBase(marker) == 47989);
    foreach (int port in new[] {47989,42989,40989,31989,29989})
    {
        File.WriteAllText(marker, port.ToString(System.Globalization.CultureInfo.InvariantCulture));
        Check(HostRoute.ReadBase(marker) == port);
        foreach (var addr in new[] {IPAddress.Loopback,IPAddress.Any,IPAddress.IPv6Any,IPAddress.IPv6Loopback,IPAddress.Parse("192.0.2.10")})
        {
            bool usable = addr.Equals(IPAddress.Loopback) ||
                (port == 47989 && (addr.Equals(IPAddress.Any) || addr.Equals(IPAddress.IPv6Any)));
            for (int mask=0; mask < 8; mask++)
            {
                var listeners = new[] {-5,0,21}.Where((offset,i) => (mask & 1 << i) != 0)
                    .Select(offset => new IPEndPoint(addr,port+offset)).ToList();
                listeners.Add(new IPEndPoint(addr,port+1));
                Check(HostRoute.Ready(port,listeners) == (mask==7 && usable));
            }
        }
    }
    foreach (string invalid in new[] {"12345","-5000"," 42989","42989\n","42989\0","","42990","47990","127.0.0.1:42989","４２９８９"})
    {
        File.WriteAllText(marker,invalid);
        try { _ = HostRoute.ReadBase(marker); Check(false); }
        catch (InvalidDataException) { count++; }
    }
    using var locked = File.Open(marker,FileMode.Open,FileAccess.Read,FileShare.None);
    try { _ = HostRoute.ReadBase(marker); Check(false); }
    catch (IOException) { count++; }
}
finally { File.Delete(marker); }
Console.WriteLine($"{count} route and readiness checks passed.");
'@ | Set-Content -LiteralPath "$work\Program.cs" -Encoding utf8
& dotnet run -c Release --project "$work\HostRouteCheck.csproj"
if ($LASTEXITCODE) { throw 'Route validation failed.' }
