# clone-new - clone the GitHub repos that are missing from this drive.
#
# Double-click clone-new.bat. The tool signs in through Git Credential
# Manager (the same sign-in git already uses), lists every repo you own
# on GitHub - public and private - and clones the ones missing from the
# drive. No config files, no lists to maintain.
#
# Repos that already exist are skipped. A folder that exists without
# .git is reported and never touched.

param(
    [string]$Drive
)

$ErrorActionPreference = 'Stop'

function Get-GitHubCredential {
    # Ask Git Credential Manager for the stored github.com sign-in.
    # First run opens the normal GitHub sign-in window once.
    $inputText = "protocol=https`nhost=github.com`n`n"
    $output = $inputText | git credential fill 2>$null
    if ($LASTEXITCODE -ne 0 -or -not $output) { return $null }
    $cred = @{}
    foreach ($line in $output) {
        if ($line -match '^([^=]+)=(.*)$') { $cred[$Matches[1]] = $Matches[2] }
    }
    if (-not $cred['password']) { return $null }
    return $cred
}

function Get-OwnedRepos {
    param([string]$Token)
    $headers = @{
        'User-Agent'    = 'clone-new'
        'Authorization' = "Bearer $Token"
        'Accept'        = 'application/vnd.github+json'
    }
    $repos = @()
    $page = 1
    do {
        $batch = Invoke-RestMethod "https://api.github.com/user/repos?affiliation=owner&per_page=100&page=$page" -Headers $headers
        $repos += @($batch)
        $page++
    } while (@($batch).Count -eq 100)
    return $repos
}

if (-not $Drive) {
    # The drive is the folder this tool lives in: E:\clone-new -> E:\
    $Drive = Split-Path $PSScriptRoot -Parent
    if (-not $Drive) { $Drive = $PSScriptRoot }
}

try {
    $cred = Get-GitHubCredential
    if (-not $cred) {
        Write-Host 'ERROR: no GitHub sign-in found. Clone any private repo once so Git Credential Manager stores your sign-in, then run again.'
        exit 1
    }

    $repos = Get-OwnedRepos -Token $cred['password']
    $cred = $null
    if ($repos.Count -eq 0) {
        Write-Host 'No repos found on this GitHub account.'
        exit 0
    }

    $cloned = 0; $skipped = 0; $failed = 0
    Write-Host "Checking $($repos.Count) repos against $Drive ..."
    Write-Host ''

    foreach ($repo in ($repos | Sort-Object name)) {
        # Only ever clone a plain repo name from github.com itself.
        if ($repo.name -notmatch '^[A-Za-z0-9_.-]+$' -or $repo.name -in @('.', '..') -or
            $repo.clone_url -notlike 'https://github.com/*') {
            Write-Host "[FAIL] $($repo.name) unexpected name or clone URL, skipped"
            $failed++
            continue
        }
        $path = Join-Path $Drive $repo.name
        if (Test-Path (Join-Path $path '.git')) {
            Write-Host "[SKIP] $($repo.name) already exists"
            $skipped++
            continue
        }
        if ((Test-Path $path) -and (Get-ChildItem $path -Force | Select-Object -First 1)) {
            Write-Host "[FAIL] $($repo.name) folder exists but is not a git repo, left untouched"
            $failed++
            continue
        }
        Write-Host "[CLONE] $($repo.name) ..."
        git clone -- $repo.clone_url $path
        if ($LASTEXITCODE -eq 0) {
            Write-Host "[OK] $($repo.name) cloned"
            $cloned++
        } else {
            Write-Host "[FAIL] $($repo.name) could not be cloned"
            $failed++
        }
        Write-Host ''
    }

    Write-Host "Done: $cloned cloned, $skipped skipped, $failed failed."
    Write-Host 'Tip: run pull-all afterwards to update every repo on the drive.'
} catch {
    Write-Host "ERROR: $($_.Exception.Message)"
    exit 1
} finally {
    if ($Host.Name -eq 'ConsoleHost' -and -not [Console]::IsInputRedirected) {
        Write-Host ''
        Read-Host 'Press Enter to close'
    }
}
