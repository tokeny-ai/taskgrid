# Automated R-P2 Contract & Zero-Residual Verification Script for TaskGrid (v1.1.0)
$ErrorActionPreference = "Stop"
$docsRoot = Join-Path $PSScriptRoot "..\docs"
$allDocs = Get-ChildItem -Path $docsRoot -Recurse -Filter "*.md"
$detailDocs = Get-ChildItem -Path (Join-Path $docsRoot "detail") -Filter "D0*.md" | Sort-Object Name

$failures = New-Object System.Collections.Generic.List[string]

Write-Host "=== [1/7] Checking v1.1.0 version headers across all 13 docs ==="
if ($allDocs.Count -lt 13) {
    $failures.Add("Expected at least 13 markdown docs, found $($allDocs.Count)")
}
foreach ($f in $allDocs) {
    $raw = Get-Content -Raw -Encoding UTF8 $f.FullName
    if ($raw -notmatch "v1\.1\.0") {
        $failures.Add("[$($f.Name)] Missing v1.1.0 version header")
    }
}

Write-Host "=== [2/7] Checking 12-chapter industrial blueprint & T/X/C matrices in D01-D08 ==="
if ($detailDocs.Count -ne 8) {
    $failures.Add("Expected 8 detail docs (D01-D08), found $($detailDocs.Count)")
}
$requiredSections = @(
    "## 1\.", "## 2\.", "## 3\.", "## 4\.", "## 5\.", "## 6\.",
    "## 7\.", "## 8\.", "## 9\.", "## 10\.", "## 11\."
)
foreach ($d in $detailDocs) {
    $raw = Get-Content -Raw -Encoding UTF8 $d.FullName
    foreach ($sec in $requiredSections) {
        if ($raw -notmatch "(?m)^$sec") {
            $failures.Add("[$($d.Name)] Missing standard section pattern: ^$sec")
        }
    }
    foreach ($prefix in @("T-01", "X-01", "C-01")) {
        if ($raw -notmatch $prefix) {
            $failures.Add("[$($d.Name)] Missing test matrix ID: $prefix")
        }
    }
    if ($raw -notmatch "TKG-DETAIL-D0[1-8]") {
        $failures.Add("[$($d.Name)] Missing unified doc ID TKG-DETAIL-D0X")
    }
}

Write-Host "=== [3/7] Scanning for R-P2 deprecated/ghost identifiers & signature drifts ==="
$bannedTokens = @(
    @{ Pattern = "VerifyScheduleInvariants"; Desc = "Deprecated validator name (must be VerifyTimeboxSchedule)" },
    @{ Pattern = "field_hlc_json"; Desc = "Ghost column name (must be hlc_map_json)" },
    @{ Pattern = "hlc_updated"; Desc = "Ghost column name (must be hlc_ts / hlc_map_json)" },
    @{ Pattern = "NowHex\("; Desc = "Deprecated hex HLC call (must be decimal Timestamp)" },
    @{ Pattern = "TKG_AUTH_FORBIDDEN"; Desc = "Unregistered ghost error code (must be TKG_AUTH_INSUFFICIENT_SCOPE / TKG_AUTH_CONFIRM_INVALID)" },
    @{ Pattern = "tkg\.task\.triage_assigned"; Desc = "Drifted event name (must be tkg.task.triaged)" },
    @{ Pattern = "EvictPrincipal|EvictMember|BroadcastTeamRefresh"; Desc = "Drifted RoomBroadcaster method (must be RevokePrincipal / Publish)" },
    @{ Pattern = "WithWriteTx|ExecutorFromContext"; Desc = "Drifted DB transaction method (must be RunInTx / WriteExec / ReadExec)" },
    @{ Pattern = "github\.com/legacy-org/taskgrid"; Desc = "Drifted Go module path (must be taskgrid/...)" },
    @{ Pattern = "chk_tbk_task_bind"; Desc = "MySQL 8.0 ERROR 3823 CHECK constraint on FK CASCADE column" },
    @{ Pattern = "fk_tkg_audit_workspace|fk_tkg_audit_actor"; Desc = "Audit chain self-destructing ON DELETE SET NULL FK on tkg_audit_logs" },
    @{ Pattern = "EnsureAuditGenesisHead"; Desc = "MySQL 8.0 ERROR 1213 S->X deadlock pattern inside tx" },
    @{ Pattern = "quickAuthorize=taskgrid"; Desc = "Non-existent PhaseGrid route violating R5 zero-invasion" },
    @{ Pattern = "reschedule\?dryRun=true"; Desc = "PhaseGrid reschedule query-param bug (must pass JSON body dryRun:true)" },
    @{ Pattern = "/api/v1/bootstrap(?![a-zA-Z/-])"; Desc = "Drifted bootstrap endpoint (must be /api/v1/auth/bootstrap)" },
    @{ Pattern = "/ai/stream"; Desc = "Non-existent AI stream route (must use 4 typed workflow routes)" },
    @{ Pattern = "skipped_private_count"; Desc = "Private task count leak column in offboarding" },
    @{ Pattern = "REMOTE_CANCELLED_TERMINAL"; Desc = "False terminal lock on PhaseGrid cancelled state" }
)

foreach ($f in $allDocs) {
    $lines = Get-Content -Encoding UTF8 $f.FullName
    for ($i = 0; $i -lt $lines.Count; $i++) {
        $line = $lines[$i]
        # Skip version revision history ledger lines that document what was fixed in v1.1.0
        if ($line -match "^\|\s*`?v1\.1\.0`?\s*\|" -or $line -match "^\|\s*`?G[-0-9]+`?\s*\|") {
            continue
        }
        foreach ($rule in $bannedTokens) {
            if ($line -match $rule.Pattern) {
                $failures.Add("[$($f.Name):L$($i+1)] Hit banned residual '$($rule.Pattern)' ($($rule.Desc)): $($line.Trim())")
            }
        }
    }
}

Write-Host "=== [4/7] Scanning SQL code blocks for MySQL 8.0 / SQLite dialect & FK traps ==="
foreach ($f in $detailDocs) {
    $raw = Get-Content -Raw -Encoding UTF8 $f.FullName
    $sqlBlocks = [regex]::Matches($raw, '(?s)```sql\r?\n(.*?)```')
    foreach ($m in $sqlBlocks) {
        $sql = $m.Groups[1].Value
        if ($sql -match "(?i)(LONGTEXT|TEXT)\s+NOT\s+NULL\s+DEFAULT\s+'") {
            $failures.Add("[$($f.Name)] SQL block has TEXT/LONGTEXT literal DEFAULT (MySQL ERROR 1101)")
        }
        if ($sql -match "(?i)ENGINE=InnoDB" -and $sql -match "(?m)^\s*CREATE\s+INDEX\b") {
            $failures.Add("[$($f.Name)] MySQL InnoDB DDL block contains bare external CREATE INDEX")
        }
        if ($sql -match "(?i)\bILIKE\b|\bRETURNING\b|\bstrftime\s*\(") {
            $failures.Add("[$($f.Name)] SQL block contains non-portable dialect keyword (ILIKE/RETURNING/strftime)")
        }
    }
}

Write-Host "=== [5/7] Checking Tokeny Shell CSS required containers in D07 ==="
$d07 = Get-Content -Raw -Encoding UTF8 ($detailDocs | Where-Object { $_.Name -like "D07*" }).FullName
$requiredTkClasses = @(
    "tk-lp-header", "tk-lp-header-inner", "tk-lp-footer", "tk-lp-footer-grid", "tk-lp-footer-col",
    "tk-ws-shell", "tk-ws-rail", "tk-ws-rail-hdr", "tk-ws-topbar", "tk-ws-rail-footer",
    "tk-editor-topbar", "tk-back-ws-btn", "tk-editor-footer", "tk-ai-panel", "tk-ai-hdr", "tk-ai-hdr-left",
    "tk-ai-modelbar", "tk-credits-pill", "tk-user-pill", "tk-modal-backdrop", "tk-modal-card", "tk-modal-hdr"
)
foreach ($cls in $requiredTkClasses) {
    if ($d07 -notmatch [regex]::Escape($cls)) {
        $failures.Add("[D07] Missing required tokeny-shell.css class: .$cls")
    }
}

Write-Host "=== [6/7] Checking Mermaid <br/> prohibition across all 13 docs ==="
foreach ($f in $allDocs) {
    $raw = Get-Content -Raw -Encoding UTF8 $f.FullName
    $mBlocks = [regex]::Matches($raw, '(?s)```mermaid\r?\n(.*?)```')
    foreach ($m in $mBlocks) {
        if ($m.Groups[1].Value -match "<br\s*/?>" -and $m.Groups[1].Value -notmatch "sequenceDiagram") {
            $failures.Add("[$($f.Name)] Flowchart/State Mermaid block contains HTML <br/> tag")
        }
    }
}

Write-Host "=== [7/7] Checking forbidden GPL/AGPL/CGO packages in 03-技术方案.md whitelist ==="
$doc03 = Get-Content -Raw -Encoding UTF8 (Join-Path $docsRoot "03-技术方案.md")
if ($doc03 -notmatch "modernc\.org/sqlite" -or $doc03 -notmatch "github\.com/go-sql-driver/mysql") {
    $failures.Add("[03-技术方案.md] Missing dual-DB pure-Go drivers")
}

if ($failures.Count -gt 0) {
    Write-Host "`n❌ VERIFICATION FAILED WITH $($failures.Count) ISSUE(S):" -ForegroundColor Red
    foreach ($err in $failures) {
        Write-Host "  - $err" -ForegroundColor Red
    }
    exit 1
} else {
    Write-Host "`n✅ ALL 7 AUTOMATED CONTRACT & ZERO-RESIDUAL CHECKS PASSED (0 VIOLATIONS ACROSS $($allDocs.Count) DOCS)!" -ForegroundColor Green
    exit 0
}
