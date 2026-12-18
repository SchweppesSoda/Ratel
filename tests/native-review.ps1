#requires -Version 7.2
$ErrorActionPreference = 'Stop'
. "$PSScriptRoot/../tools/native-review.ps1"
$a = [guid]::NewGuid().ToString()
$b = [guid]::NewGuid().ToString()
$rows = @(
    [pscustomobject]@{ record_id=$a; parent_ids=''; project='fixture'; lineage='root'; named_session_index_entry='True'; desktop_reference_count='0'; rollout_count_in_native_dirs='1' }
    [pscustomobject]@{ record_id=$b; parent_ids=$a; project='fixture'; lineage='known'; named_session_index_entry='True'; desktop_reference_count='0'; rollout_count_in_native_dirs='1' }
)
$project = 'D:\fixture'
$facts = @{}
$records = foreach ($row in $rows) {
    $facts[$row.record_id] = @{ sqlite=$true; rollouts=1; title_lines=1; missing_guardian=$false }
    @{ native_thread_id=$row.record_id; engine='codex'; record_key=@{store=@{path='fixture'}}
       project_key=@{value="\\?\$project"}; lineage_status=$row.lineage; classification='healthy'
       parent_thread_ids=@($row.parent_ids); descendant_thread_ids=@(); references=@() }
}
$records[0].descendant_thread_ids = @($b)
$inventory = @{ goal_status='complete'; goal_satisfied=$true; records=$records
    native_evidence=@{title_index_verified=$true; title_index_fingerprint=('f'*64); records=$facts
        schema_checked=$true; families_verified=1; family_members_verified=2; family_issues=@{}; authorizes_delete=$false} }
function Assert-RatelReviewRejected {
    try { $null = Get-RatelReviewedFamily $rows $inventory $project fixture }
    catch { return }
    throw 'Drift was accepted.'
}
$groups = @(Get-RatelReviewedFamily $rows $inventory $project fixture)
if ($groups.Count -ne 1 -or $groups[0].Members.Count -ne 2) { throw 'Incorrect family.' }
foreach ($change in @(
    @{schema_checked=$false}, @{families_verified=0}, @{family_members_verified='2'},
    @{family_issues=@{unverified_members=1}}, @{family_issues=$null},
    @{authorizes_delete=$true}, @{title_index_fingerprint=''}
)) {
    $key = @($change.Keys)[0]
    $original = $inventory.native_evidence[$key]
    $inventory.native_evidence[$key] = $change[$key]
    Assert-RatelReviewRejected
    $inventory.native_evidence[$key] = $original
}
$facts[$b].sqlite = 'false'
Assert-RatelReviewRejected
$facts[$b].sqlite = $true
$facts[$b].missing_guardian = 'false'
Assert-RatelReviewRejected
$facts[$b].missing_guardian = $false
$extra = [guid]::NewGuid().ToString()
$facts[$extra] = $facts[$b]
Assert-RatelReviewRejected
$facts.Remove($extra)
$jsonInventory = $inventory | ConvertTo-Json -Depth 20 | ConvertFrom-Json
if (@(Get-RatelReviewedFamily $rows $jsonInventory $project fixture).Count -ne 1) { throw 'JSON review failed.' }
$physical = @{device=12; file_id='34'}
$source = @{source_kind='paseo_registry';scope='fixture';blocker_code='frontend_store_unqualified';source_identity=$physical}
$inventory.frontend_protection = @{sources=@($source);frontend_scope_sha256=('a'*64)}
$inventory.native_evidence.store_identity = $physical
$inventory.native_evidence.database_identity = $physical
$digest = [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData(
    [Text.Encoding]::UTF8.GetBytes(($groups[0].Members -join "`n"))))
$blocked = @{command='delete';subcommand='plan';goal_status='blocked';preflight_stage='frontend_protection'
    goal_satisfied=$false;modified=$false;mutation_started=$false;operation_id=''
    counts=@{action_count=0;batch_count=0;blocked_count=1};blockers=@($source.Clone())
    request_evidence=@{authorizes_delete=$false;record_count=2;record_ids_sha256=$digest;frontend_scope_sha256=('a'*64)
        codex_home='fixture';codex_bin='exe';store_identity=$physical;database_identity=$physical;binary_identity=$physical}}
function Test-RatelRefusalFixture {
    Assert-RatelReviewedRefusal $blocked $inventory $groups[0].Members fixture exe $physical
}
Test-RatelRefusalFixture
$source.risk = 'unclassified_profile_member'
foreach ($reason in $null,'profile_layout_incomplete',@('unclassified_profile_member','other')) {
    if ($null -ne $reason) { $blocked.blockers[0].risk = $reason }
    $rejected = $false
    try { Test-RatelRefusalFixture } catch { $rejected = $true }
    if (!$rejected) { throw 'Changed or absent risk classification accepted.' }
}
$blocked.blockers[0].risk = $source.risk
Test-RatelRefusalFixture
foreach ($key in 'plan_sha256','plan_path','actions','batches','child_batches','native_plan') {
    $blocked[$key] = 'unexpected'
    $rejected = $false
    try { Test-RatelRefusalFixture } catch { $rejected = $true }
    if (!$rejected) { throw "Conflicting refusal accepted in $key" }
    $blocked.Remove($key)
}
foreach ($key in 'action_count','batch_count','blocked_count') {
    $value = $blocked.counts[$key]
    $blocked.counts[$key] = [string]$value
    $rejected = $false
    try { Test-RatelRefusalFixture } catch { $rejected = $true }
    if (!$rejected) { throw "Non-numeric refusal count accepted in $key" }
    $blocked.counts[$key] = $value
}
foreach ($key in 'record_ids_sha256','frontend_scope_sha256','binary_identity','store_identity','database_identity','record_count','codex_home') {
    $saved = $blocked.request_evidence[$key]
    $blocked.request_evidence[$key] = 'changed'
    $rejected = $false
    try { Test-RatelRefusalFixture } catch { $rejected = $true }
    if (!$rejected) { throw "Unbound request accepted in $key" }
    $blocked.request_evidence[$key] = $saved
}
$blocked.blockers[0].source_identity = @{device=12;file_id='35'}
$rejected = $false
try { Test-RatelRefusalFixture } catch { $rejected = $true }
if (!$rejected) { throw 'Replaced source accepted.' }
$inventory.snapshot_id = 'inventory:v1:fixture'
$source.coverage = 'partial'
$source.reference_status = 'no_match_in_checked_fields'
$source.counts = @{sessions=1}
$source.member_fingerprints = @{wal=('c'*64); other=('d'*64)}
$inventory.frontend_protection.status = 'blocked'
$before = $inventory | ConvertTo-Json -Depth 20 | ConvertFrom-Json
function Assert-RatelDriftDetected($Change, $Expected) {
    $after = $before | ConvertTo-Json -Depth 20 | ConvertFrom-Json
    & $Change $after
    try { Assert-RatelReviewUnchanged $before $after }
    catch {
        if ($_.Exception.Message -notlike "*$Expected*" -or $_.Exception.Message.Contains($a)) {
            throw 'Unexpected or unredacted drift diagnostic.'
        }
        return
    }
    throw 'Changed review was accepted.'
}
Assert-RatelReviewUnchanged $before ($before | ConvertTo-Json -Depth 20 | ConvertFrom-Json)
foreach ($issue in 'changed','listing_changed_or_unavailable','identity_or_alias_unverified') {
    $unstable = $before | ConvertTo-Json -Depth 20 | ConvertFrom-Json
    $unstable.frontend_protection.sources[0] | Add-Member -NotePropertyName root_members_issue -NotePropertyValue $issue
    $rejected = $false
    try { Assert-RatelReviewUnchanged $unstable $unstable }
    catch { $rejected = $_.Exception.Message -like '*paseo_registry*root_members_issue*' }
    if (!$rejected) { throw 'Two internally unstable observations passed the comparison.' }
}
Assert-RatelDriftDetected {param($v) $v.frontend_protection.sources[0].counts.sessions++} 'paseo_registry counts'
Assert-RatelDriftDetected {param($v) $v.frontend_protection.sources[0].member_fingerprints.wal='e'*64} 'paseo_registry wal'
Assert-RatelDriftDetected {param($v) $v.frontend_protection.sources[0].member_fingerprints | Add-Member -NotePropertyName sqlite_journal -NotePropertyValue ('d'*64)} 'paseo_registry sqlite_journal'
Assert-RatelDriftDetected {param($v) $v.records[0].lineage_status='changed'} 'Native'
Assert-RatelDriftDetected {param($v) $v.frontend_protection.sources[0].source_identity.file_id='77'} 'paseo_registry source_identity'
Assert-RatelDriftDetected {param($v) $v.frontend_protection.sources[0].coverage='unavailable'} 'paseo_registry coverage'
Assert-RatelDriftDetected {param($v) $v.frontend_protection.sources[0].reference_status='candidate_found'} 'paseo_registry reference_status'
Assert-RatelDriftDetected {param($v) $v.frontend_protection.sources[0] | Add-Member -NotePropertyName matched_ids -NotePropertyValue @($a)} 'paseo_registry matched_ids'
Assert-RatelDriftDetected {param($v) $v.native_evidence.records.$a.title_lines=3} 'Native'
Assert-RatelDriftDetected {param($v) $v.frontend_protection.frontend_scope_sha256='b'*64} 'scope'
$selected = $before | ConvertTo-Json -Depth 20 | ConvertFrom-Json
$selected | Add-Member -NotePropertyName count -NotePropertyValue 2
$full = $selected | ConvertTo-Json -Depth 20 | ConvertFrom-Json
$new = $full.records[0] | ConvertTo-Json -Depth 20 | ConvertFrom-Json
$new.native_thread_id = [guid]::NewGuid().ToString()
$full.records += $new
$full.count++
$scope = Get-RatelReviewedScope $rows $full $selected fixture
if ($scope.retained -ne 1 -or $scope.selected -ne 2 -or $scope.total -ne 3) {
    throw 'A later record in the same project changed the reviewed scope.'
}
foreach ($change in @(
    {param($v) $v.records[2].native_thread_id=$a},
    {param($v) $v.records[1].native_thread_id=[guid]::NewGuid().ToString()},
    {param($v) $v.records[1].classification='changed'},
    {param($v) $v.records[2].record_key.store.path='other'},
    {param($v) $v.goal_satisfied='false'},
    {param($v) $v.count++}
)) {
    $invalid = $full | ConvertTo-Json -Depth 20 | ConvertFrom-Json
    & $change $invalid
    $rejected = $false
    try { $null = Get-RatelReviewedScope $rows $invalid $selected fixture }
    catch { $rejected = !$_.Exception.Message.Contains($a) }
    if (!$rejected) { throw 'Unverified membership accepted or private record exposed.' }
}
$records[0].descendant_thread_ids += [guid]::NewGuid().ToString()
Assert-RatelReviewRejected
$records[0].descendant_thread_ids = @($b)
$records[1].record_key.store.path = 'other'
Assert-RatelReviewRejected
$records[1].record_key.store.path = 'fixture'
$facts[$b].title_lines = 2
Assert-RatelReviewRejected
$facts[$b].title_lines = 1
$rows[1].record_id = $a
Assert-RatelReviewRejected
# Exercise an unfiltered generation with three later arrivals and a
# deliberately shuffled selection. No production files or identifiers.
function Test-RatelReviewedGeneration {
    $paths = 'D:\test-a','D:\test-b','D:\test-c'
    $items = @()
    $selection = @()
    $evidence = @{}
    $sizes = @(38,8,2,2,2,2,2,1,1) + @(1)*9 + @(6)
    for ($g = 0; $g -lt $sizes.Count; $g++) {
        $path = if ($g -lt 14) { $paths[0] } elseif ($g -lt 18) { $paths[1] } else { $paths[2] }
        $isolated = $g -ge 9 -and $g -lt 18
        $ids = @(1..$sizes[$g] | ForEach-Object { [guid]::NewGuid().ToString() })
        for ($i = 0; $i -lt $ids.Count; $i++) {
            $id = $ids[$i]
            $parent = if ($i) { $ids[[math]::Min(1,$i-1)] } else { '' }
            $next = if ($i -le 1) { @($ids | Select-Object -Skip ($i+1)) }
            $lineage = if ($isolated) { 'unknown' } elseif ($parent) { 'known' } else { 'root' }
            $class = if ($isolated) { 'broken_relation' } else { 'healthy' }
            $items += [pscustomobject]@{record_id=$id;parent_ids=$parent;project=[IO.Path]::GetFileName($path)
                lineage=$lineage;named_session_index_entry='True';desktop_reference_count='0'
                rollout_count_in_native_dirs=([int](!$isolated)).ToString()}
            $evidence[$id] = @{sqlite=$true;rollouts=[int](!$isolated);title_lines=1;missing_guardian=$isolated}
            $selection += [pscustomobject]@{native_thread_id=$id;engine='codex';record_key=@{store=@{path='synthetic'}}
                project_key=@{value=$path};lineage_status=$lineage;classification=$class;references=@()
                parent_thread_ids=@($parent | Where-Object { $_ });descendant_thread_ids=@($next | Where-Object { $_ })}
        }
    }
    [array]::Reverse($selection)
    $selected = @{count=73;records=$selection;goal_status='complete';goal_satisfied=$true;snapshot_id='selected'
        native_evidence=@{schema_checked=$true;families_verified=19;family_members_verified=73;family_issues=@{}
            records=$evidence;title_index_verified=$true;title_index_fingerprint=('1'*64);authorizes_delete=$false}}
    $full = $selected | ConvertTo-Json -Depth 20 | ConvertFrom-Json
    foreach ($i in 1..60) {
        $new = $selection[0] | ConvertTo-Json -Depth 20 | ConvertFrom-Json
        $new.native_thread_id = [guid]::NewGuid().ToString()
        $new.project_key.value = $paths[$i%3]
        $full.records += $new
        $full.count++
    }
    $review = Get-RatelReviewedScope $items $full $selected synthetic
    $groups = @(Get-RatelReviewedFamily $items $selected $paths synthetic)
    $actual = @($groups | ForEach-Object { $_.Members } | Sort-Object)
    if ($review.retained -ne 60 -or $groups.Count -ne 19 -or
        ($actual -join ',') -cne (($items.record_id | Sort-Object) -join ',')) { throw 'Review selection changed.' }
    $selection[-1].descendant_thread_ids = @($items[1].record_id)
    $rejected = $false
    try { $null = Get-RatelReviewedFamily $items $selected $paths synthetic } catch { $rejected = $true }
    if (!$rejected) { throw 'Missing grandchildren accepted.' }
}
Test-RatelReviewedGeneration
'Isolated review checks passed.'
