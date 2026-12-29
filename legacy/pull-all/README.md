![Pull All](assets/banner-jellykit.svg)

# pull-all

> [فارسی](README_fa.md)

Pull every git repo on your projects drive with one double-click. The companion tool to [clone-new](https://github.com/erffanhub-00/clone-new): clone-new adds the repos you don't have, pull-all updates the ones you do.

Made for anyone who keeps all their projects in one folder or drive and wants them all up to date in one go.

## Requirements

- Windows
- [Git for Windows](https://git-scm.com/download/win) in your PATH

## Install

Clone or download this repo into your projects drive, for example `E:\pull-all`:

```powershell
git clone https://github.com/erffanhub-00/pull-all.git E:\pull-all
```

## How it works

1. Double-click `pull-all.bat`.
2. Every git repo in the top level of the drive, plus every path in `repos.txt`, is pulled and reported: updated, already up to date, failed, or skipped.

## Safe by design

Only fast-forwards: `git pull --ff-only`. A repo with local changes, local commits, or no upstream branch is reported as FAIL and left untouched — nothing is merged, rebased, or overwritten behind your back.

## Adding a repo

Top-level repos on the drive are discovered automatically. For a repo that lives somewhere else, add its full path to `repos.txt`, one path per line. Lines starting with `#` are ignored.

## Files

- `pull-all.bat` — double-click entry point.
- `pull-all.ps1` — the pull logic, with an updated/up-to-date/failed/skipped summary.
- `repos.txt` — extra repo paths, on top of auto-discovery.

## Security

Run it only on repos you trust: `git pull` inside a repo can run that repo's own git configuration and hooks, like any git command. Nothing here sends your data anywhere; it only talks to each repo's own remote.

## License

MIT — see [LICENSE](LICENSE).

---

## Me
[![Telegram](https://img.shields.io/badge/Telegram-erffan__hub-blue?style=for-the-badge&logo=telegram)](https://t.me/erffan_hub)
[![Twitter](https://img.shields.io/badge/Twitter-@Erffanhub__00-000000?style=for-the-badge&logo=x&logoColor=white)](https://x.com/Erffanhub_00)
[![Gist](https://img.shields.io/badge/Gist-Profile-000000?style=for-the-badge&logo=github)](https://gist.github.com/erffanhub-00)
[![Github](https://img.shields.io/badge/Github-Profile-000000?style=for-the-badge&logo=github)](https://github.com/erffanhub-00)
