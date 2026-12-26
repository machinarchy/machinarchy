#!/bin/sh
# Puts the website together in site/dist: the pages of this folder, the brand
# files and the demo of the web UI. Needs Node.js and `npm ci` in web/.
set -eu
cd "$(dirname "$0")/.."
out=site/dist
rm -rf "$out"
mkdir -p "$out/fonts"
cp -R site/index.html site/404.html site/site.css site/site.js site/hero.svg site/media "$out"
cp docs/brand/assets/machinarchy-mark-small.svg "$out/favicon.svg"
cp docs/brand/assets/rivet-with-banner.svg "$out/rivet.svg"
cp docs/brand/assets/github-social-preview.png "$out/social.png"
for font in chakra-petch:600 figtree:400 figtree:600 martian-mono:400; do
  name=${font%:*}
  cp "web/node_modules/@fontsource/$name/files/$name-latin-${font#*:}-normal.woff2" "$out/fonts/"
  cp "web/node_modules/@fontsource/$name/LICENSE" "$out/fonts/$name-LICENSE"
done
npm --prefix web run build:demo
cp -R web/dist-demo "$out/demo"
rm -f "$out/demo/.gitkeep"
echo "The website is in $out. To look at it: python3 -m http.server --directory $out 8000"
