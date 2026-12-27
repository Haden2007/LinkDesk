# Run on a consenting Windows test peer in an unlocked user session. No sound, disk or network I/O.
$ErrorActionPreference='Stop'
Add-Type -AssemblyName System.Windows.Forms,System.Drawing
[Windows.Forms.Application]::EnableVisualStyles()
$form=[Windows.Forms.Form]::new()
$form.Text='LinkDesk input check'
$form.FormBorderStyle='None'
$form.WindowState='Maximized'
$form.KeyPreview=$true
$form.BackColor='#101827'
$form.StartPosition='CenterScreen'
$form.AutoScaleMode='None'
$testState=@{step=0}
$colors=@('#28D7BB','#FAAC35','#7A78F7','#42D758')
$steps=@('Click the center of the circle','Scroll down over the circle','Press Tab','Input verified')
$blocks=@('#BE4097','#32BDE5','#F97938','#A8DE4A')
$form.Add_Paint({
    param($sender,$e)
    $w=$sender.ClientSize.Width;$h=$sender.ClientSize.Height
    $g=$e.Graphics
    $g.SmoothingMode='AntiAlias'
    $scale=[math]::Min($w,$h)
    $font=[Drawing.Font]::new('Segoe UI',[single]($scale*0.029),[Drawing.FontStyle]::Bold,[Drawing.GraphicsUnit]::Pixel)
    $format=[Drawing.StringFormat]::new()
    $format.Alignment='Center'
    $format.LineAlignment='Center'
    $brush=[Drawing.SolidBrush]::new([Drawing.ColorTranslator]::FromHtml($colors[$testState.step]))
    try {
        $g.DrawString('LinkDesk    /    Input check',$font,[Drawing.Brushes]::White,[single]($w/2),[single]($h*.18),$format)
        $g.FillEllipse($brush,[single]($w*.5-$scale*.13),[single]($h*.5-$scale*.13),[single]($scale*.26),[single]($scale*.26))
        $g.DrawString($steps[$testState.step],$font,[Drawing.Brushes]::White,[single]($w/2),[single]($h*.81),$format)
        $g.DrawString('Esc to exit',$font,[Drawing.Brushes]::Gray,[single]($w/2),[single]($h*.91),$format)
        for ($i=0;$i -lt 4;$i++){
            $brush.Color=[Drawing.ColorTranslator]::FromHtml($blocks[$i])
            $x=$w*.5+$scale*(@(-.34,.34,-.34,.34)[$i])
            $y=$h*.5+$scale*(@(-.19,-.19,.19,.19)[$i])
            $g.FillRectangle($brush,[single]($x-.04*$scale),[single]($y-.04*$scale),[single]($scale*.08),[single]($scale*.08))
        }
    } finally {$brush.Dispose();$font.Dispose();$format.Dispose()}
})
function Test-Center($eventArgs){
    $size=$form.ClientSize
    $dx=$eventArgs.X-$size.Width/2
    $dy=$eventArgs.Y-$size.Height/2
    return ($dx*$dx+$dy*$dy -lt [Math]::Pow([Math]::Min($size.Width,$size.Height)*.13,2))
}
$form.Add_MouseClick({
    param($sender,$e)
    if($testState.step -eq 0 -and $e.Button -eq 'Left' -and (Test-Center $e)){
        $testState.step=1;$sender.Invalidate()
    }
})
$form.Add_MouseWheel({
    param($sender,$e)
    if($testState.step -eq 1 -and $e.Delta -lt 0 -and (Test-Center $e)){
        $testState.step=2;$sender.Invalidate()
    }
})
$form.Add_PreviewKeyDown({param($sender,$e) if($e.KeyCode -eq 'Tab'){$e.IsInputKey=$true}})
$form.Add_KeyDown({
    param($sender,$e)
    if($e.KeyCode -eq 'Escape'){$sender.Close()}
    if($testState.step -eq 2 -and $e.KeyCode -eq 'Tab'){
        $testState.step=3;$e.Handled=$true;$sender.Invalidate()
    }
})
$timeout=[Windows.Forms.Timer]::new()
$timeout.Interval=180000
$timeout.Add_Tick({$form.Close()})
$timeout.Start()
try {
    $form.Add_Shown({$form.Activate()})
    [Windows.Forms.Application]::Run($form)
    "completed steps=$($testState.step)"
} finally {$timeout.Dispose();$form.Dispose()}
