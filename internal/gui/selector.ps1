$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
[System.Windows.Forms.Application]::EnableVisualStyles()
function Encode-Cell([string]$value) {
    [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($value))
}
function Decode-Cell([string]$value) {
    [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($value))
}
function Invoke-Selector([string]$Request) {
    [Console]::Out.WriteLine($Request)
    [Console]::Out.Flush()
    $line = [Console]::In.ReadLine()
    if ($null -eq $line) { throw 'The Ratel process closed.' }
    $parts = $line.Split([char]9,2)
    if ($parts.Count -ne 2) { throw 'Unexpected response from Ratel.' }
    [pscustomobject]@{Kind=$parts[0]; Text=(Decode-Cell $parts[1])}
}
function New-Button([string]$label) {
    $button = New-Object Windows.Forms.Button
    $button.Text = $label
    $button.AutoSize = $true
    return $button
}
$form = New-Object Windows.Forms.Form
$form.Text = 'Ratel — Codex conversations'
$form.Size = New-Object Drawing.Size(1050,680)
$form.MinimumSize = New-Object Drawing.Size(640,400)
$form.StartPosition = 'CenterScreen'
$panel = New-Object Windows.Forms.FlowLayoutPanel
$panel.Dock = 'Bottom'
$panel.AutoSize = $true
$refresh = New-Button 'Refresh'
$review = New-Button 'Review selection'
$close = New-Button 'Close'
$review.Enabled = $false
$panel.Controls.AddRange(@($refresh,$review,$close))
$split = New-Object Windows.Forms.SplitContainer
$split.Dock = 'Fill'
$split.Orientation = 'Horizontal'
$list = New-Object Windows.Forms.ListView
$list.Dock = 'Fill'
$list.View = 'Details'
$list.FullRowSelect = $true
$list.MultiSelect = $true
$list.HideSelection = $false
$list.AccessibleName = 'Codex conversations'
foreach ($col in @(@('Conversation',270),@('Title',220),@('Project',220),@('Status',120),@('Store',260))) {
    [void]$list.Columns.Add($col[0],$col[1])
}
$detail = New-Object Windows.Forms.TextBox
$detail.Dock = 'Fill'
$detail.Multiline = $true
$detail.ReadOnly = $true
$detail.ScrollBars = 'Both'
$detail.WordWrap = $false
$detail.AccessibleName = 'Operation result'
$split.Panel1.Controls.Add($list)
$split.Panel2.Controls.Add($detail)
$form.Controls.Add($split)
$form.Controls.Add($panel)
function Refresh-Conversations {
    $reply = Invoke-Selector 'LIST'
    $list.Items.Clear()
    $review.Enabled = $false
    if ($reply.Kind -ne 'ROWS') { $detail.Text = $reply.Text; return }
    if ($reply.Text.Length -gt 0) {
        foreach ($line in $reply.Text.Split([char]10)) {
            $cells = @($line.Split([char]9) | ForEach-Object { Decode-Cell $_ })
            $row = New-Object Windows.Forms.ListViewItem($cells[0])
            foreach ($cell in $cells[1..4]) { [void]$row.SubItems.Add($cell) }
            [void]$list.Items.Add($row)
        }
    }
    $list.SelectedItems.Clear()
    $review.Enabled = $false
    $detail.Text = ('Conversations in the selected store: ' + $list.Items.Count)
}
$refresh.Add_Click({ Refresh-Conversations })
$list.Add_SelectedIndexChanged({ $review.Enabled = $list.SelectedItems.Count -gt 0 })
$review.Add_Click({ [void]$form.BeginInvoke([Action]{
    $ids = @($list.SelectedItems | ForEach-Object { Encode-Cell $_.Text })
    $plan = Invoke-Selector ((@('PREVIEW') + $ids) -join [char]9)
    if ($plan.Kind -ne 'PLAN') { $detail.Text = $plan.Text; return }
    $dialog = New-Object Windows.Forms.Form
    $dialog.Text = 'Review permanent deletion'
    $dialog.StartPosition = 'CenterParent'
    $dialog.Size = New-Object Drawing.Size(800,540)
    $text = New-Object Windows.Forms.TextBox
    $text.Multiline = $true
    $text.ReadOnly = $true
    $text.Dock = 'Fill'
    $text.ScrollBars = 'Both'
    $text.Text = $plan.Text.Replace([string][char]10,[Environment]::NewLine)
    $actions = New-Object Windows.Forms.FlowLayoutPanel
    $actions.Dock = 'Bottom'
    $actions.AutoSize = $true
    $closed = New-Object Windows.Forms.CheckBox
    $closed.AutoSize = $true
    $closed.Text = 'I have closed the affected clients'
    $apply = New-Button 'Delete selected'
    $apply.Enabled = $false
    $apply.DialogResult = 'OK'
    $cancel = New-Button 'Cancel'
    $cancel.DialogResult = 'Cancel'
    $closed.Add_CheckedChanged({ $apply.Enabled = $closed.Checked })
    $actions.Controls.AddRange(@($closed,$apply,$cancel))
    $dialog.Controls.Add($text)
    $dialog.Controls.Add($actions)
    $dialog.CancelButton = $cancel
    $confirmed = $dialog.ShowDialog($form) -eq 'OK' -and $closed.Checked
    $dialog.Dispose()
    if ($confirmed) {
        $result = Invoke-Selector ('APPLY'+ [char]9 +'CLIENTS_CLOSED')
        Refresh-Conversations
    } else { $result = Invoke-Selector 'CANCEL' }
    $detail.Text = $result.Text
}) })
$close.Add_Click({ $form.Close() })
$form.Add_Shown({ $split.SplitterDistance = [int]($split.Height * 0.65); Refresh-Conversations })
[void]$form.ShowDialog()
[Console]::Out.WriteLine('QUIT')
$form.Dispose()
