![Clone New](assets/banner-jellykit.svg)

# clone-new

> [English](README.md)

ریپوهای گیت‌هابی که روی درایو پروژه‌هات نیستن رو با یه دابل‌کلیک کلون کن. ابزار همراه [pull-all](https://github.com/erffanhub-00/pull-all) است: pull-all ریپوهایی که داری رو به‌روز می‌کنه، clone-new اونایی که نداری رو اضافه می‌کنه.

نه فایل تنظیماتی در کاره، نه لیستی که نگهش داری. ابزار از همون ورود گیت‌هابی که گیت روی سیستمت داره استفاده می‌کنه، همه ریپوهایی که مال تو هستن رو از گیت‌هاب می‌گیره — عمومی و خصوصی — و اونایی که روی درایو نیستن رو کلون می‌کنه.

## نیازمندی‌ها

- ویندوز
- [Git for Windows](https://git-scm.com/download/win) در PATH، با یه بار ورود به گیت‌هاب (کلون‌کردن هر ریپوی خصوصی این کار رو می‌کنه)

## نصب

این ریپو رو توی درایو پروژه‌هات کلون یا دانلود کن، مثلاً `E:\clone-new`:

```powershell
git clone https://github.com/erffanhub-00/clone-new.git E:\clone-new
```

## چطور کار می‌کنه

1. روی `clone-new.bat` دابل‌کلیک کن.
2. هر ریپویی که روی گیت‌هاب مال توست با درایو چک می‌شه. اونایی که نیستن کنار همین پوشه کلون می‌شن؛ اونایی که هستن رد می‌شن.
3. بعدش pull-all رو اجرا کن تا همه ریپوهای درایو به‌روز بشن.

پوشه‌ای که هست ولی `.git` نداره گزارش می‌شه و اصلاً دست نمی‌خوره. خلاصه آخر کار تعداد cloned و skipped و failed رو گزارش می‌ده.

## فایل‌ها

- `clone-new.bat` — نقطه شروع با دابل‌کلیک.
- `clone-new.ps1` — کل منطق: ورود، پیدا‌کردن ریپوها، کلون.

## امنیت

ورود گیت‌هابت از Git Credential Manager خونده می‌شه، فقط برای گرفتن لیست ریپوها از `api.github.com` استفاده می‌شه و هیچ‌جا ذخیره، چاپ یا ارسال نمی‌شه. فقط اسم‌های ساده ریپو با آدرس کلون `github.com` کلون می‌شن.

## لایسنس

MIT — فایل [LICENSE](LICENSE) رو ببین.

---

## Me
[![Telegram](https://img.shields.io/badge/Telegram-erffan__hub-blue?style=for-the-badge&logo=telegram)](https://t.me/erffan_hub)
[![Twitter](https://img.shields.io/badge/Twitter-@Erffanhub__00-000000?style=for-the-badge&logo=x&logoColor=white)](https://x.com/Erffanhub_00)
[![Gist](https://img.shields.io/badge/Gist-Profile-000000?style=for-the-badge&logo=github)](https://gist.github.com/erffanhub-00)
[![Github](https://img.shields.io/badge/Github-Profile-000000?style=for-the-badge&logo=github)](https://github.com/erffanhub-00)
