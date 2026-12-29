# pull-all.ps1
# Pulls every git repo listed in repos.txt + every git repo in the top level of this drive.
# Add a new repo: add its path as a new line in repos.txt (one path per line, # = comment).
# Safe: only fast-forwards (git pull --ff-only). Repos with local changes,
# local commits or no upstream are reported as FAIL and left untouched.
# Output is in English (terminal-safe).

param(
    [string]$ScanRoot = ''
)

$ErrorActionPreference = 'Continue'

if (-not $PSScriptRoot) {
    $PSScriptRoot = Split-Path -Parent $MyInvocation.MyCommand.Path
}

function Pause-AtEnd {
    # No pause when input is redirected (scheduled task, pipe) -- otherwise
    # the script would wait forever. In a real console (double-click) it pauses.
    if ([System.Console]::IsInputRedirected) { return }
    try {
        Write-Host 'Press any key to exit...'
        [void][System.Console]::ReadKey($true)
    } catch {
        try { Read-Host 'Press Enter to exit' | Out-Null } catch {}
    }
}

# --- git must exist ---------------------------------------------------------
$git = Get-Command git -ErrorAction SilentlyContinue
if (-not $git) {
    Write-Host 'ERROR: git was not found in PATH. Install Git for Windows and try again.' -ForegroundColor Red
    Pause-AtEnd
    exit 1
}

# --- collect repo paths -----------------------------------------------------
$driveRoot = if ($ScanRoot) { $ScanRoot } else { [System.IO.Path]::GetPathRoot((Resolve-Path $PSScriptRoot).Path) }

$candidates = @()

$reposFile = Join-Path $PSScriptRoot 'repos.txt'
if (Test-Path -LiteralPath $reposFile) {
    foreach ($line in (Get-Content -LiteralPath $reposFile)) {
        $line = $line.Trim().Trim('"')
        if ($line -and -not $line.StartsWith('#')) { $candidates += $line }
    }
}

# Auto-discover: top-level folders of the drive that contain a .git folder
foreach ($dir in (Get-ChildItem -LiteralPath $driveRoot -Directory -ErrorAction SilentlyContinue)) {
    if (Test-Path -LiteralPath (Join-Path $dir.FullName '.git')) {
        $candidates += $dir.FullName
    }
}

# Resolve to full paths and remove duplicates (case-insensitive)
$repos = @()
foreach ($c in $candidates) {
    try { $full = (Resolve-Path -LiteralPath $c -ErrorAction Stop).Path } catch { $full = $c }
    if ($repos -notcontains $full) { $repos += $full }
}

if ($repos.Count -eq 0) {
    Write-Host "No repos found. Add paths to repos.txt (one per line) next to this script." -ForegroundColor Yellow
    Pause-AtEnd
    exit 0
}

Write-Host "Pulling $($repos.Count) repos..."
Write-Host ''

# --- pull each repo ---------------------------------------------------------
$updated = 0; $uptodate = 0; $failed = 0; $skipped = 0

foreach ($repo in $repos) {
    $name = Split-Path $repo -Leaf

    if (-not (Test-Path -LiteralPath $repo)) {
        Write-Host "[SKIP] $name -- folder not found: $repo" -ForegroundColor DarkGray
        $skipped++
        continue
    }
    if (-not (Test-Path -LiteralPath (Join-Path $repo '.git'))) {
        Write-Host "[SKIP] $name -- not a git repo" -ForegroundColor DarkGray
        $skipped++
        continue
    }

    $branch = (& git -C $repo branch --show-current 2>$null)
    if (-not $branch) { $branch = '(detached)' }

    $out = (& git -C $repo pull --ff-only 2>&1 | Out-String)
    $code = $LASTEXITCODE

    if ($code -eq 0) {
        if ($out -match 'Already up[- ]to[- ]date') {
            Write-Host "[OK]   $name ($branch) -- already up to date" -ForegroundColor Green
            $uptodate++
        } else {
            $summary = ($out -split "`n" | Where-Object { $_ -match 'Updating |files? changed|insertions|deletions' } | ForEach-Object { $_.Trim() }) -join ' | '
            if (-not $summary) { $summary = 'updated' }
            Write-Host "[NEW]  $name ($branch) -- $summary" -ForegroundColor Cyan
            $updated++
        }
    } else {
        $errLines = ($out -split "`n" | Where-Object { $_.Trim() -ne '' } | ForEach-Object { $_.Trim() })
        $useful = @($errLines | Where-Object { $_ -match 'error|fatal' })
        if ($useful.Count -gt 0) { $err = ($useful | Select-Object -First 2) -join ' ' }
        else { $err = ($errLines | Select-Object -First 2) -join ' ' }
        Write-Host "[FAIL] $name ($branch) -- $err" -ForegroundColor Red
        $failed++
    }
}

# --- summary ----------------------------------------------------------------
Write-Host ''
Write-Host "Summary: $($repos.Count) repos -- $updated updated, $uptodate up to date, $failed failed, $skipped skipped."
if ($failed -gt 0) {
    Write-Host 'Failed repos were left untouched -- check them manually (usually local changes, local commits, or no upstream branch).' -ForegroundColor Yellow
}

Pause-AtEnd
exit 0
