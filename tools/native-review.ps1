#requires -Version 7.2
# Load with dot sourcing. Review only. No client lifecycle or mutation commands.
function Test-RatelCanonicalId($Value) {
    $id = [guid]::Empty
    $Value -is [string] -and [guid]::TryParseExact($Value, 'D', [ref]$id) -and $Value -ceq $id.ToString()
}

function Get-RatelReviewRowIndex([object[]]$Rows) {
    $byID = @{}
    foreach ($row in $Rows) {
        if (!(Test-RatelCanonicalId $row.record_id) -or $byID.ContainsKey($row.record_id)) {
            throw 'Expected unique canonical UUIDs.'
        }
        $byID[$row.record_id] = $row
    }
    return $byID
}

# Compare the exact selection to the separate unfiltered scan. Preserve
# later arrivals even when they share a reviewed project or parent.
function Get-RatelReviewedScope {
    param(
        [Parameter(Mandatory)][object[]]$Rows,
        [Parameter(Mandatory)]$Full,
        [Parameter(Mandatory)]$Selected,
        [Parameter(Mandatory)][string]$CodexHome
    )
    Set-StrictMode -Version Latest
    $ErrorActionPreference = 'Stop'
    $expected = Get-RatelReviewRowIndex $Rows
    $all = @{}
    foreach ($scan in $Full,$Selected) {
        if ($scan.goal_status -cne 'complete' -or $scan.goal_satisfied -isnot [bool] -or !$scan.goal_satisfied -or
            !$scan.snapshot_id -or $scan.records.Count -ne $scan.count) {
            throw 'Incomplete native inventory.'
        }
    }
    foreach ($record in $Full.records) {
        $id = $record.native_thread_id
        if (!(Test-RatelCanonicalId $id) -or
            $all.ContainsKey($id) -or $record.engine -cne 'codex' -or $record.record_key.store.path -cne $CodexHome) {
            throw 'Unverified full inventory membership or store.'
        }
        $all[$id] = $record
    }
    foreach ($record in $Selected.records) {
        $id = $record.native_thread_id
        if (!$expected.ContainsKey($id) -or $id -cne $expected[$id].record_id -or !$all.ContainsKey($id) -or
            !(Test-RatelSameProjection $record $all[$id])) {
            throw 'Selected record missing, duplicated or changed since the full inventory.'
        }
        $expected.Remove($id)
    }
    if ($expected.Count) { throw 'Selection omits an approved record.' }
    [pscustomobject]@{total=$all.Count; selected=$Rows.Count; retained=$all.Count-$Rows.Count}
}

function Get-RatelReviewFieldNames($Value) {
    if ($Value -is [Collections.IDictionary]) { return $Value.Keys }
    if ($Value -is [pscustomobject]) { return $Value.PSObject.Properties | ForEach-Object Name }
    throw 'Expected a review object.'
}

function Get-RatelReviewedFamily {
    param(
        [Parameter(Mandatory)][object[]]$Rows,
        [Parameter(Mandatory)]$Inventory,
        [Parameter(Mandatory)][string[]]$Projects,
        [Parameter(Mandatory)][string]$CodexHome
    )
    Set-StrictMode -Version Latest
    $ErrorActionPreference = 'Stop'
    $evidence = $Inventory.native_evidence
    if ($Inventory.goal_status -cne 'complete' -or $Inventory.goal_satisfied -isnot [bool] -or !$Inventory.goal_satisfied -or
        $Inventory.records.Count -ne $Rows.Count -or $evidence.title_index_verified -isnot [bool] -or
        !$evidence.title_index_verified -or $evidence.title_index_fingerprint -cnotmatch '^[a-f0-9]{64}$' -or
        $evidence.authorizes_delete -isnot [bool] -or $evidence.authorizes_delete -or
        $evidence.schema_checked -isnot [bool] -or !$evidence.schema_checked -or
        @(Get-RatelReviewFieldNames $evidence.family_issues).Count -ne 0 -or
        @(Get-RatelReviewFieldNames $evidence.records).Count -ne $Rows.Count -or
        ($evidence.family_members_verified -isnot [int] -and $evidence.family_members_verified -isnot [long]) -or
        $evidence.family_members_verified -ne $Rows.Count) {
        throw 'Incomplete inventory or changed scope. Reconcile original receipts before continuing.'
    }
    $names = @($Projects | ForEach-Object { [IO.Path]::GetFileName($_) } | Sort-Object -Unique)
    if ($names.Count -ne $Projects.Count) { throw 'Ambiguous project names.' }
    $byID = Get-RatelReviewRowIndex $Rows
    $seen = @{}
    $trees = @{}
    $descendants = @{}
    foreach ($record in $Inventory.records) {
        $id = $record.native_thread_id
        $row = $byID[$id]
        if (!$row -or $seen.ContainsKey($id) -or $id -cne $row.record_id -or
            $record.record_key.store.path -cne $CodexHome -or $record.engine -cne 'codex') {
            throw 'Unexpected record or store.'
        }
        $path = $record.project_key.value -creplace '^\\\\\?\\', ''
        $facts = $evidence.records.$id
        $guardian = $row.lineage -ceq 'unknown'
        $class = if ($guardian) { 'broken_relation' } else { 'healthy' }
        if ($row.lineage -cnotin 'unknown','known','root' -or
            (($row.lineage -ceq 'known') -ne [bool]$row.parent_ids) -or
            $path -cnotin $Projects -or [IO.Path]::GetFileName($path) -cne $row.project -or
            $record.lineage_status -cne $row.lineage -or $record.classification -cne $class -or
            ($record.parent_thread_ids -join ',') -cne $row.parent_ids -or
            $record.references.Count.ToString() -cne $row.desktop_reference_count -or
            $facts.sqlite -isnot [bool] -or !$facts.sqlite -or
            $facts.missing_guardian -isnot [bool] -or $facts.missing_guardian -ne $guardian -or
            $facts.rollouts.ToString() -cne $row.rollout_count_in_native_dirs -or
            $facts.title_lines -ne [int][bool]::Parse($row.named_session_index_entry)) {
            throw 'Project, relation, Desktop or index evidence changed.'
        }
        $seen[$id] = $record
        $ancestor = $row
        for ($i = 0; $ancestor.parent_ids; $i++) {
            if ($i -ge $Rows.Count -or !(Test-RatelCanonicalId $ancestor.parent_ids) -or !$byID.ContainsKey($ancestor.parent_ids)) {
                throw 'Cycle or absent parent.'
            }
            $ancestor = $byID[$ancestor.parent_ids]
            if (!$descendants.ContainsKey($ancestor.record_id)) {
                $descendants[$ancestor.record_id] = [Collections.Generic.List[string]]::new()
            }
            $descendants[$ancestor.record_id].Add($id)
            if ($ancestor.project -cne $row.project) { throw 'Cross-project family.' }
        }
        $trees[$ancestor.record_id] += ,$id
    }
    if (($evidence.families_verified -isnot [int] -and $evidence.families_verified -isnot [long]) -or
        $trees.Count -ne $evidence.families_verified) {
        throw 'Family count differs from the native review.'
    }
    foreach ($id in $seen.Keys) {
        if ((($descendants[$id] | Sort-Object) -join ',') -cne (($seen[$id].descendant_thread_ids | Sort-Object) -join ',')) {
            throw 'Descendant closure changed.'
        }
    }
    foreach ($root in ($trees.Keys | Sort-Object)) {
        [pscustomobject]@{ Members = @($trees[$root] | Sort-Object) }
    }
}

function Read-RatelReviewedRows {
    param([Parameter(Mandatory)][string]$Path, [Parameter(Mandatory)][string]$SHA256)
    # Hash and parse exactly the same bytes, even if the name is rebound.
    $bytes = [IO.File]::ReadAllBytes((Resolve-Path -LiteralPath $Path).ProviderPath)
    if ([Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($bytes)) -ne $SHA256) {
        throw 'Review CSV digest changed.'
    }
    [Text.UTF8Encoding]::new($false,$true).GetString($bytes).TrimStart([char]0xfeff) | ConvertFrom-Csv
}

function Test-RatelSameProjection($Left, $Right) {
    (ConvertTo-Json -InputObject $Left -Depth 100 -Compress) -ceq
    (ConvertTo-Json -InputObject $Right -Depth 100 -Compress)
}

# Compare two selected --inspect-clients responses from the same binary.
# Report only product and field names. A stable observation grants no lease.
function Assert-RatelReviewUnchanged {
    param([Parameter(Mandatory)]$Before, [Parameter(Mandatory)]$After)
    Set-StrictMode -Version Latest
    $ErrorActionPreference = 'Stop'
    if ($Before.goal_status -cne 'complete' -or $After.goal_status -cne 'complete' -or
        $Before.goal_satisfied -isnot [bool] -or !$Before.goal_satisfied -or
        $After.goal_satisfied -isnot [bool] -or !$After.goal_satisfied -or
        !$Before.snapshot_id -or $Before.snapshot_id -cne $After.snapshot_id -or
        !(Test-RatelSameProjection $Before.records $After.records) -or
        !$Before.native_evidence -or !(Test-RatelSameProjection $Before.native_evidence $After.native_evidence)) {
        throw 'Native inventory or inspected evidence changed or incomplete.'
    }
    $initial = $Before.frontend_protection
    $final = $After.frontend_protection
    if (!$initial.frontend_scope_sha256 -or $initial.frontend_scope_sha256 -cne $final.frontend_scope_sha256 -or
        $initial.sources.Count -ne $final.sources.Count) {
        throw 'Frontend protection scope changed.'
    }
    $knownKinds = 'paseo_registry','t3_registry','cindy','paseo_browser','t3_browser','orca','herdr'
    foreach ($scan in $initial,$final) {
        $seen = @{}
        foreach ($source in $scan.sources) {
            if (!$source.scope -or $seen.ContainsKey($source.scope)) { throw 'Frontend source scope changed.' }
            $seen[$source.scope] = $true
            $kind = if ($source.source_kind -cin $knownKinds) { $source.source_kind } else { 'frontend' }
            $stable = $source.PSObject.Properties['root_members_stable']
            $issue = $source.PSObject.Properties['inspection_issue']
            if ($source.PSObject.Properties['root_members_issue'] -or $source.PSObject.Properties['changed_member_groups'] -or
                ($stable -and ($stable.Value -isnot [bool] -or !$stable.Value)) -or
                ($issue -and $issue.Value -cin 'source_identity_changed','root_enumeration_failed')) {
                throw "Evidence changed for $kind root_members_issue."
            }
        }
    }
    if (Test-RatelSameProjection $initial $final) { return }
    foreach ($source in $initial.sources) {
        $next = @($final.sources | Where-Object scope -CEQ $source.scope)
        if ($next.Count -ne 1) { throw 'Frontend source scope changed.' }
        if (Test-RatelSameProjection $source $next[0]) { continue }
        $kind = $source.source_kind
        if ($kind -cnotin $knownKinds) { $kind = 'frontend' }
        $fields = foreach ($name in 'source_identity','risk','coverage','reference_status','matched_ids','matched_fields',
            'counts','incomplete_counts','inspection_issue','root_members_stable','root_members_issue','changed_member_groups') {
            $left = $source.PSObject.Properties[$name]
            $right = $next[0].PSObject.Properties[$name]
            if ([bool]$left -ne [bool]$right -or ($left -and !(Test-RatelSameProjection $left.Value $right.Value))) { $name }
        }
        $left = $source.PSObject.Properties['member_fingerprints']
        $right = $next[0].PSObject.Properties['member_fingerprints']
        if ($left -and $right) {
            foreach ($group in 'root','database','wal','shm','journal','other','sqlite_database','sqlite_wal',
                'sqlite_shm','sqlite_journal','indexeddb','local_storage','session_storage','locations','creations') {
                $first = $left.Value.PSObject.Properties[$group]
                $last = $right.Value.PSObject.Properties[$group]
                if ([bool]$first -ne [bool]$last -or ($first -and $first.Value -cne $last.Value)) {
                    $fields = @($fields) + $group
                }
            }
        }
        if (!$fields) { $fields = 'other metadata' }
        throw "Evidence changed for $kind $($fields -join ', ')."
    }
    throw 'Frontend protection or client observation changed.'
}

# Validate an early refusal, never an approval. Do not log the request,
# records, root paths or the original inventory when a comparison fails.
function Assert-RatelReviewedRefusal {
    param(
        [Parameter(Mandatory)]$Result,
        [Parameter(Mandatory)]$Inventory,
        [Parameter(Mandatory)][string[]]$Members,
        [Parameter(Mandatory)][string]$CodexHome,
        [Parameter(Mandatory)][string]$Binary,
        [Parameter(Mandatory)]$BinaryIdentity
    )
    Set-StrictMode -Version Latest
    $ErrorActionPreference = 'Stop'
    function Assert-RatelSameObject($Observed, $Expected) {
        if ([string]$Expected.device -cnotmatch '^[0-9]+$' -or [string]$Expected.file_id -cnotmatch '^[0-9]+$' -or
            [string]$Observed.device -cne [string]$Expected.device -or [string]$Observed.file_id -cne [string]$Expected.file_id) {
            throw 'Physical identity changed.'
        }
    }
    $fields = @(Get-RatelReviewFieldNames $Result)
    foreach ($field in 'plan_sha256','plan_path','actions','batches','child_batches','native_plan') {
        if ($field -in $fields) { throw 'Unexpected plan or dispatch evidence in an early refusal.' }
    }
    foreach ($value in $Result.counts.action_count, $Result.counts.batch_count, $Result.counts.blocked_count, $Result.request_evidence.record_count) {
        if ($value -isnot [long] -and $value -isnot [int]) { throw 'Non-integer preflight count.' }
    }
    $sources = @($Inventory.frontend_protection.sources)
    if ($Result.command -cne 'delete' -or $Result.subcommand -cne 'plan' -or
        $Result.goal_status -cne 'blocked' -or $Result.preflight_stage -cne 'frontend_protection' -or
        $Result.operation_id -cne '' -or $Result.goal_satisfied -isnot [bool] -or $Result.goal_satisfied -or
        $Result.modified -isnot [bool] -or $Result.modified -or $Result.mutation_started -isnot [bool] -or $Result.mutation_started -or
        $Result.counts.action_count -ne 0 -or $Result.counts.batch_count -ne 0 -or
        !$sources.Count -or $Result.counts.blocked_count -ne $sources.Count -or $Result.blockers.Count -ne $sources.Count) {
        throw 'Expected only a blocked, unstarted preflight.'
    }
    $request = $Result.request_evidence
    $ordered = @($Members | Sort-Object -Unique)
    $bytes = [Text.Encoding]::UTF8.GetBytes(($ordered -join "`n"))
    $digest = [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($bytes))
    if ($request.authorizes_delete -isnot [bool] -or $request.authorizes_delete -or
        $request.frontend_scope_sha256 -cnotmatch '^[0-9a-f]{64}$' -or
        $request.frontend_scope_sha256 -cne $Inventory.frontend_protection.frontend_scope_sha256 -or
        $ordered.Count -ne $Members.Count -or $request.record_count -ne $Members.Count -or
        $request.record_ids_sha256 -ne $digest -or $request.codex_home -cne $CodexHome -or $request.codex_bin -cne $Binary) {
        throw 'Preflight request differs from reviewed selection.'
    }
    Assert-RatelSameObject $request.binary_identity $BinaryIdentity
    Assert-RatelSameObject $request.store_identity $Inventory.native_evidence.store_identity
    Assert-RatelSameObject $request.database_identity $Inventory.native_evidence.database_identity
    $seen = @{}
    foreach ($source in $sources) {
        $found = @($Result.blockers | Where-Object { $_.scope -ceq $source.scope })
        if ($seen.ContainsKey($source.scope) -or $found.Count -ne 1 -or $found[0].source_kind -cne $source.source_kind -or
            $source.blocker_code -cne 'frontend_store_unqualified' -or $found[0].blocker_code -cne $source.blocker_code) {
            throw 'Independent protection requirements changed.'
        }
        $expectedRisk = 'risk' -cin @(Get-RatelReviewFieldNames $source)
        $observedRisk = 'risk' -cin @(Get-RatelReviewFieldNames $found[0])
        if ($expectedRisk -ne $observedRisk -or ($expectedRisk -and
            ($source.risk -isnot [string] -or $source.risk -cnotmatch '^[a-z0-9_]+$' -or
             $found[0].risk -isnot [string] -or $source.risk -cne $found[0].risk))) {
            throw 'Frontend risk classification changed.'
        }
        Assert-RatelSameObject $found[0].source_identity $source.source_identity
        $seen[$source.scope] = $true
    }
}
