![Sync All](assets/banner-jellykit.svg)

# sync-all

> [فارسی](README_fa.md)

Keep your projects folder in sync with your GitHub account from one terminal menu: clone the repos you are missing, pull the ones you have — safely, and only after you confirm the plan.

Made for anyone who keeps all their projects in one folder or drive and wants the whole folder to match GitHub, without surprises.

## Requirements

- Windows (also runs on Linux/macOS)
- [Git for Windows](https://git-scm.com/download/win) in your PATH, signed in to GitHub once (Git Credential Manager stores it)
- Optional: [Git LFS](https://git-lfs.com) if your repos use it

## Install

Download `sync-all.exe` from Releases, or build it yourself:

```powershell
git clone https://github.com/erffanhub-00/sync-all.git
cd sync-all
go build -o sync-all.exe .
```

Put the exe anywhere; on first run it suggests its own folder as the projects folder, and you can change it from the menu. The choice is saved in your OS config folder — no list files, no config files beside your projects.

## How it works

1. Run `sync-all.exe`. It checks first — changing nothing — and shows a full report before you choose anything: ready to update, on GitHub but not on this computer yet (exact names), needs your attention with the reason and what to do, only-on-this-computer repos, and already-up-to-date ones. Unsaved local work is always reported in plain words.
2. Pick from the menu: **Sync all**, **Clone missing**, **Pull all**, **Pull one**, **Change folder**, **Quit**. Arrow keys move, Enter selects.
3. Every action shows its exact plan first. Toggle items with Space; blocked repos are shown with their reason and cannot be selected. Nothing runs until you confirm.
4. After running, you get a per-repo result with before/after commit SHAs, then a fresh rescan.

## Safe by design

- Only clean, behind-only repos are pulled, and only with `git pull --ff-only`. Dirty, diverged, ahead (unpushed), detached, hook/filter-carrying and otherwise suspicious repos are reported and never touched. Nothing is merged, rebased, reset, stashed, deleted or renamed behind your back.
- Before each pull, sync-all fetches again and checks the remote still points at the exact commit you confirmed. If the fetch fails or the remote moved, that repo is cancelled — cached state is never trusted.
- After each pull it verifies HEAD, a clean working tree and no half-finished operation. On failure it reports and stops; it never tries to roll back.
- Clones go to a temporary sibling folder first, are verified, and are moved into place only if the destination still does not exist. A failed clone never leaves a broken folder, and an existing folder — even an empty one — is never overwritten.
- v1 syncs GitHub HTTPS repos only. Forks and archived repos are display-only; SSH remotes, multiple remotes, GitHub Enterprise and LFS-without-support are blocked with a clear reason.
- Esc during work stops new operations and terminates the running git process; unfinished items are reported as such, then the real state is rescanned. It never promises a clean stop it cannot guarantee.

## Security

Your stored GitHub sign-in is read through git's own credential helper, kept in memory only for the API calls that list your repos, and never written to a file, log, report or URL. Clone and pull are executed by your installed git with its own credential helper. Run sync-all only on repos you trust, like any git tool.

## Flags

- `--folder <path>` — set the projects folder (saved for next runs)
- `--report` — print the scan report and exit, change nothing
- `--version`

## License

MIT — see [LICENSE](LICENSE).

---

## Me
[![Telegram](https://img.shields.io/badge/Telegram-erffan__hub-blue?style=for-the-badge&logo=telegram)](https://t.me/erffan_hub)
[![Twitter](https://img.shields.io/badge/Twitter-@Erffanhub__00-000000?style=for-the-badge&logo=x&logoColor=white)](https://x.com/Erffanhub_00)
[![Gist](https://img.shields.io/badge/Gist-Profile-000000?style=for-the-badge&logo=github)](https://gist.github.com/erffanhub-00)
[![Github](https://img.shields.io/badge/Github-Profile-000000?style=for-the-badge&logo=github)](https://github.com/erffanhub-00)
