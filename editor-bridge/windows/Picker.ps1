param([switch]$Session, [switch]$SelfTest)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing

function New-FileDrop([string[]]$Paths) {
    $data = New-Object Windows.Forms.DataObject
    $data.SetData([Windows.Forms.DataFormats]::FileDrop, $Paths)
    return $data
}

if ($SelfTest) {
    $sample = [string[]]@($PSCommandPath, (Join-Path $PSScriptRoot 'editor-bridge.exe'))
    $drop = New-FileDrop $sample
    $roundtrip = $drop.GetData([Windows.Forms.DataFormats]::FileDrop)
    if ($roundtrip.Count -ne 2 -or $roundtrip[1] -ne $sample[1] -or !(Test-Path -LiteralPath $sample[1])) {
        throw 'FileDrop check failed'
    }
    Write-Output 'WinForms FileDrop roundtrip OK'
    return
}
if (!$Session) {
    $server = (Read-Host 'Unimich HTTPS origin').TrimEnd('/')
    if ($server -notmatch '^https://[a-zA-Z0-9.-]+(:[0-9]+)?$') { throw 'Invalid HTTPS origin' }
    $key = Read-Host 'Read-only API key' -AsSecureString
    try {
        $credential = [PSCredential]::new('picker', $key)
        $credential.GetNetworkCredential().Password | & (Join-Path $PSScriptRoot 'editor-bridge.exe') -browse -server $server -app resolve -dir (Join-Path $HOME 'Unimich Media')
        if ($LASTEXITCODE) { throw 'Picker exited with an error' }
    } finally { $key.Dispose() }
    return
}
$base = [Console]::ReadLine()
if ($base -cnotmatch '^http://127\.0\.0\.1:\d+/[A-Za-z0-9_-]+/$') { throw 'Invalid session' }
$client = [Net.WebClient]::new()
$client.Proxy = $null
$client.Encoding = [Text.Encoding]::UTF8
function Invoke-Picker([string]$Route, [object]$Payload) {
    $client.Headers['Origin'] = ([uri]$base).GetLeftPart([UriPartial]::Authority)
    $client.Headers['Content-Type'] = 'application/json'
    $body = ConvertTo-Json -InputObject $Payload -Compress
    $client.UploadString($base + $Route, $body) | ConvertFrom-Json
}

[Windows.Forms.Application]::EnableVisualStyles()
$form = New-Object Windows.Forms.Form
$form.Text = 'Unimich | Windows Preview'
$form.ClientSize = [Drawing.Size]::new(960,660)
$form.MinimumSize = [Drawing.Size]::new(720,480)
function Add-Control($Type, $Text, $X, $Y, $Width, $Height) {
    $c = New-Object ("Windows.Forms." + $Type)
    $c.Text = $Text
    $c.SetBounds($X,$Y,$Width,$Height)
    $form.Controls.Add($c)
    return $c
}
$query = Add-Control TextBox '' 12 14 350 26
$search = Add-Control Button 'Search' 372 10 84 30
$prepare = Add-Control Button 'Prepare files' 466 10 108 30
$drag = Add-Control Button 'Drag files' 584 10 100 30
$drag.Enabled = $false
$grid = Add-Control ListView '' 12 52 936 562
$grid.Anchor = 'Top, Bottom, Left, Right'
$grid.View = 'LargeIcon'
$grid.HideSelection = $false
$status = Add-Control Label 'Search or leave blank for recent media' 12 626 936 26
$status.Anchor = 'Bottom, Left, Right'
$form.AcceptButton = $search
$images = New-Object Windows.Forms.ImageList
$images.ImageSize = [Drawing.Size]::new(144,100)
$images.ColorDepth = 'Depth32Bit'
$grid.LargeImageList = $images
$grid.Add_SelectedIndexChanged({ $drag.Enabled = $false })
$search.Add_Click({
    $form.UseWaitCursor = $true
    $grid.Items.Clear()
    $images.Images.Clear()
    $drag.Enabled = $false
    try {
        $page = Invoke-Picker 'search' @{ Query=$query.Text; Page=1 }
        foreach ($item in $page.Items) {
            if (!$item.Supported) { continue }
            $row = $grid.Items.Add($item.OriginalFileName)
            $row.Tag = $item.ID
            try {
                $bytes = $client.DownloadData($base + 'thumb/' + $item.ID)
                $stream = [IO.MemoryStream]::new($bytes)
                try {
                    $image = [Drawing.Image]::FromStream($stream)
                    try { $row.ImageIndex = $images.Images.Add($image, [Drawing.Color]::Transparent) }
                    finally { $image.Dispose() }
                } finally { $stream.Dispose() }
            } catch { $row.ToolTipText = 'Thumbnail unavailable' }
        }
        $status.Text = 'First page | Ctrl+click to select files, then Prepare files'
    } catch { $status.Text = 'Search failed. Check server and permissions.' }
    finally { $form.UseWaitCursor = $false }
})
$prepare.Add_Click({
    if (!$grid.SelectedItems.Count) { return }
    $form.UseWaitCursor = $true
    $drag.Enabled = $false
    try {
        $ids = [string[]]@($grid.SelectedItems | ForEach-Object { $_.Tag })
        $paths = [string[]]@(Invoke-Picker 'prepare' $ids)
        if ($paths.Count -ne $ids.Count) { throw 'Incomplete selection' }
        $drag.Tag = New-FileDrop $paths
        $drag.Enabled = $true
        $status.Text = 'Drag NAS files into Resolve'
    } catch { $status.Text = 'Check the NAS UUID service, SMB access and original permissions.' }
    finally { $form.UseWaitCursor = $false }
})
$drag.Add_MouseDown({
    if ($_.Button -eq 'Left') { [void]$drag.DoDragDrop($drag.Tag, [Windows.Forms.DragDropEffects]::Copy) }
})
try { [void]$form.ShowDialog() }
finally { $form.Dispose(); $images.Dispose(); $client.Dispose() }
