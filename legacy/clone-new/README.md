![Clone New](assets/banner-jellykit.svg)

# clone-new

> [فارسی](README_fa.md)

Clone the GitHub repos that are missing from your projects drive, with one double-click. The companion tool to [pull-all](https://github.com/erffanhub-00/pull-all): pull-all updates the repos you have, clone-new adds the ones you don't.

No config files and no lists to maintain. The tool uses the GitHub sign-in git already has on your machine, asks GitHub for every repo you own — public and private — and clones the ones missing from the drive.

## Requirements

- Windows
- [Git for Windows](https://git-scm.com/download/win) in your PATH, signed in to GitHub once (cloning any private repo does this)

## Install

Clone or download this repo into your projects drive, for example `E:\clone-new`:

```powershell
git clone https://github.com/erffanhub-00/clone-new.git E:\clone-new
```

## How it works

1. Double-click `clone-new.bat`.
2. Every repo you own on GitHub is checked against the drive. Missing ones are cloned next to this folder; existing ones are skipped.
3. Run pull-all afterwards to update every repo on the drive.

A folder that exists without `.git` is reported and never touched. The summary at the end reports cloned, skipped, and failed counts.

## Files

- `clone-new.bat` — double-click entry point.
- `clone-new.ps1` — the whole logic: sign-in, repo discovery, clone.

## Security

Your GitHub sign-in is read from Git Credential Manager, used only to list your repos from `api.github.com`, and never stored, printed, or sent anywhere else. Only plain repo names with a `github.com` clone URL are ever cloned.

## License

MIT — see [LICENSE](LICENSE).

---

## Me
[![Telegram](https://img.shields.io/badge/Telegram-erffan__hub-blue?style=for-the-badge&logo=telegram)](https://t.me/erffan_hub)
[![Twitter](https://img.shields.io/badge/Twitter-@Erffanhub__00-000000?style=for-the-badge&logo=x&logoColor=white)](https://x.com/Erffanhub_00)
[![Gist](https://img.shields.io/badge/Gist-Profile-000000?style=for-the-badge&logo=github)](https://gist.github.com/erffanhub-00)
[![Github](https://img.shields.io/badge/Github-Profile-000000?style=for-the-badge&logo=github)](https://github.com/erffanhub-00)
