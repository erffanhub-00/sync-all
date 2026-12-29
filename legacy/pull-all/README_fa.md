![Pull All](assets/banner-jellykit.svg)

# pull-all

> [English](README.md)

همه ریپوهای گیت روی درایو پروژه‌هات رو با یه دابل‌کلیک پول کن. ابزار همراه [clone-new](https://github.com/erffanhub-00/clone-new) است: clone-new ریپوهایی که نداری رو اضافه می‌کنه، pull-all اونایی که داری رو به‌روز می‌کنه.

برای هر کسی که همه پروژه‌هاش رو توی یه پوشه یا درایو نگه می‌داره و می‌خواد همه‌شون با یه حرکت به‌روز بشن.

## نیازمندی‌ها

- ویندوز
- [Git for Windows](https://git-scm.com/download/win) در PATH

## نصب

این ریپو رو توی درایو پروژه‌هات کلون یا دانلود کن، مثلاً `E:\pull-all`:

```powershell
git clone https://github.com/erffanhub-00/pull-all.git E:\pull-all
```

## چطور کار می‌کنه

1. روی `pull-all.bat` دابل‌کلیک کن.
2. هر ریپوی گیت توی سطح اول درایو، به‌علاوه هر مسیری توی `repos.txt`، پول و گزارش می‌شه: به‌روز شد، از قبل به‌روز بود، نشد، یا رد شد.

## امن طراحی شده

فقط fast-forward: یعنی `git pull --ff-only`. ریپویی که تغییر لوکال، کامیت لوکال یا برنچ upstream نداره، FAIL گزارش می‌شه و دست‌نخورده می‌مونه؛ هیچی پشت سرت merge یا rebase یا بازنویسی نمی‌شه.

## اضافه‌کردن ریپو

ریپوهای سطح اول درایو خودشون پیدا می‌شن. برای ریپویی که جای دیگه‌ایه، مسیر کاملش رو به `repos.txt` اضافه کن، هر خط یه مسیر. خط‌هایی که با `#` شروع می‌شن نادیده گرفته می‌شن.

## فایل‌ها

- `pull-all.bat` — نقطه شروع با دابل‌کلیک.
- `pull-all.ps1` — منطق پول، با خلاصه updated/up-to-date/failed/skipped.
- `repos.txt` — مسیرهای اضافه، روی کشف خودکار.

## امنیت

فقط روی ریپوهایی اجراش کن که بهشون اعتماد داری: `git pull` داخل یه ریپو می‌تونه تنظیمات و هوک‌های گیت همون ریپو رو اجرا کنه، مثل هر دستور گیت دیگه‌ای. اینجا هیچ داده‌ای جایی ارسال نمی‌شه؛ فقط با ریموت خود هر ریپو حرف می‌زنه.

## لایسنس

MIT — فایل [LICENSE](LICENSE) رو ببین.

---

## Me
[![Telegram](https://img.shields.io/badge/Telegram-erffan__hub-blue?style=for-the-badge&logo=telegram)](https://t.me/erffan_hub)
[![Twitter](https://img.shields.io/badge/Twitter-@Erffanhub__00-000000?style=for-the-badge&logo=x&logoColor=white)](https://x.com/Erffanhub_00)
[![Gist](https://img.shields.io/badge/Gist-Profile-000000?style=for-the-badge&logo=github)](https://gist.github.com/erffanhub-00)
[![Github](https://img.shields.io/badge/Github-Profile-000000?style=for-the-badge&logo=github)](https://github.com/erffanhub-00)
