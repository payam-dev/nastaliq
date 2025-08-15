
#!/usr/bin/env bash
set -e
mkdir -p assets/fonts
echo "Downloading Noto Nastaliq Urdu (Google Fonts)..."
# Primary source: Google Fonts specimen page provides family, but direct URLs can change.
# We use fonts.google.com API via Google Fonts helper mirror.
URL="https://fonts.google.com/download?family=Noto%20Nastaliq%20Urdu"
# Fallback mirror (community): https://gwfh.mranftl.com
echo "If direct download fails, open the page and drop the TTF into assets/fonts manually."
echo "Opening browser is recommended to ensure latest version."
echo "Trying to download zip..."
if command -v curl >/dev/null 2>&1; then
  curl -L "$URL" -o /tmp/noto-nastaliq.zip || true
elif command -v wget >/dev/null 2>&1; then
  wget -O /tmp/noto-nastaliq.zip "$URL" || true
else
  echo "Install curl or wget to auto-download. Exiting."
  exit 0
fi
if [ -f /tmp/noto-nastaliq.zip ]; then
  echo "Extracting..."
  unzip -o /tmp/noto-nastaliq.zip -d /tmp/noto-nastaliq >/dev/null 2>&1 || true
  # Try to find ttf/otf
  find /tmp/noto-nastaliq -iname "*Nastaliq*Urdu*.ttf" -o -iname "*Nastaliq*Urdu*.otf" | while read f; do
    cp "$f" assets/fonts/
  done
  echo "Done. Ensure a file like assets/fonts/NotoNastaliqUrdu-Regular.ttf exists."
fi
