#requires -Version 7.2
# Uses a local WinForms fixture only, never a real remote computer.
$ErrorActionPreference='Stop'
$dir=Join-Path ([IO.Path]::GetTempPath()) ("LinkDesk-agent-test-"+[guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory $dir | Out-Null
Copy-Item -LiteralPath "$PSScriptRoot\..\..\AgentSession.cs","$PSScriptRoot\..\..\AgentSession.Windows.cs" -Destination $dir
@'
<Project Sdk="Microsoft.NET.Sdk">
<PropertyGroup>
<OutputType>Exe</OutputType><TargetFramework>net10.0-windows</TargetFramework>
<UseWindowsForms>true</UseWindowsForms><Nullable>enable</Nullable><ImplicitUsings>enable</ImplicitUsings>
</PropertyGroup>
</Project>
'@|Set-Content "$dir\Fixture.csproj"
@'
using System.IO.Pipes;
using System.Diagnostics;
using System.Text.Json;
using LinkDesk;
class Fixture : Form {
    int clicks, scrolls, keys;
    protected override void WndProc(ref Message m) {
        if (m.Msg == 0x201) clicks++;
        if (m.Msg == 0x20a) scrolls++;
        if (m.Msg == 0x100 && m.WParam == 9) keys++;
        base.WndProc(ref m);
    }
    [STAThread] static void Main() {
        ApplicationConfiguration.Initialize();
        using var f = new Fixture {Text="LinkDesk · Agent test", BackColor=Color.White, ClientSize=new Size(420,240)};
        f.Paint += (_,e) => e.Graphics.FillRectangle(Brushes.Orange, 45,45,150,80);
        f.Shown+= async (_,_)=>{
          f.Activate();
          await Task.Delay(300);
          try {
            using var process = Process.GetCurrentProcess();
            using var service = new AgentSession(process, AgentAccess.Control);
            await Task.Run(async ()=>{
                async Task<JsonElement> Call(object value) {
                    using var pipe=new NamedPipeClientStream(".", $"LinkDesk.Agent.v1.{Environment.ProcessId}", PipeDirection.InOut,PipeOptions.Asynchronous|PipeOptions.CurrentUserOnly);
                    await pipe.ConnectAsync(2000);
                    using var writer=new StreamWriter(pipe){AutoFlush=true};
                    await writer.WriteLineAsync(JsonSerializer.Serialize(value));
                    var line=await new StreamReader(pipe).ReadLineAsync().WaitAsync(TimeSpan.FromSeconds(3));
                    return JsonSerializer.Deserialize<JsonElement>(line!);
                }
                async Task<string> Observe(){
                    var img=await Call(new {op="observe"});
                    if(!img.GetProperty("ok").GetBoolean()) throw new Exception(img.ToString());
                    using var bitmap=new Bitmap(new MemoryStream(img.GetProperty("png").GetBytesFromBase64()));
                    if(bitmap.GetPixel(55,55).ToArgb()!=Color.Orange.ToArgb()) throw new Exception("Wrong image");
                    return img.GetProperty("frame").GetString()!;
                }
                async Task Check(object request, bool success) {
                    var result=await Call(request);
                    if(result.GetProperty("ok").GetBoolean()!=success)throw new Exception(result.ToString());
                }
                await Check(new {op="status"},true);
                await Check(new {op="exec"},false);
                await Check(new {op="click",x=2,y=2,frame="old"},false);
                await Check(new {op="click",x=-1,y=2,frame=await Observe()},false);
                var first=await Observe();
                await Check(new {op="click",x=51,y=51,frame=first},true);
                await Check(new {op="click",x=51,y=51,frame=first},false);
                await Check(new {op="scroll",x=50,y=51,steps=1,frame=await Observe()},true);
                await Check(new {op="key",key="Tab",frame=await Observe()},true);
                await Task.Delay(100);
            });
            if(f.clicks!=1 || f.scrolls!=1 || f.keys!=1)throw new Exception($"Unexpected input {f.clicks} {f.scrolls} {f.keys}");
            f.Hide();
            if(service.Active) throw new Exception("hidden window still active");
            Console.WriteLine("PASS agent capture, bounds, replay, click, scroll, Tab, hidden window");
          } catch(Exception e){Console.WriteLine(e.Message); Environment.ExitCode=1;}
          finally {f.Close();}
        };
        Application.Run(f);
    }
}
'@|Set-Content "$dir\Program.cs"
dotnet run --project "$dir\Fixture.csproj"
if ($LASTEXITCODE) { throw "Agent test failed in $dir" }
