
# Nastaliq Site (Go)

بک‌اند گولنگ که متن فارسی را به تصویر **نستعلیق** (PNG/SVG) تبدیل می‌کند + گالری + افکت سادهٔ تصویر.
بدون هزینه، بدون وابستگی به سرویس خارجی. از کتابخانهٔ `tdewolff/canvas` برای شیپینگ متن‌های راست‌به‌چپ استفاده شده.

## سریع‌ترین اجرا
```bash
# 1) فونت نستعلیق را دانلود و قرار بده
./scripts/fetch_fonts.sh
# یا دستی فایل ttf/otf فونت Noto Nastaliq Urdu را در assets/fonts بگذار

# 2) اجرا
go mod tidy
go run .

# 3) مرورگر
http://localhost:8080/web/index.html
```

## Docker
```bash
docker build -t nastaliq-site .
docker run --rm -p 8080:8080 -v $(pwd)/storage:/app/storage nastaliq-site
```

## API
- `POST /api/nastaliq` → JSON ورودی:
  ```json
  {"text":"سلام","sizePt":72,"widthMM":0,"paddingMM":12,"color":"#111111","bg":"","format":"png","save":true}
  ```
  خروجی: متادیتا + URL فایل ذخیره‌شده در `storage/renders`.

- `GET /api/renders?limit=50` → آخرین خروجی‌ها

- `POST /api/stylize` → `multipart/form-data` با فیلد `file` و اختیاری `levels`, `threshold`

## پوشه‌ها
- `assets/fonts` ← فونت‌های نستعلیق (مثلاً NotoNastaliqUrdu)
- `storage/renders` ← خروجی‌های متن به تصویر
- `storage/uploads` ← آپلودهای کاربر و افکت‌ها
- `web` ← فرانت سبک
