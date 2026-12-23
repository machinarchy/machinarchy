# Sources of the ready-made pictures

One drawing for each PNG. Open a file in a browser to see it, and in a text editor to change it.

| Drawing | Size | Its PNG |
|---|---|---|
| `github-avatar.svg` | 1024 × 1024 | [`github-avatar.png`](../github-avatar.png) |
| `github-social-preview.svg` | 1280 × 640 | [`github-social-preview.png`](../github-social-preview.png) |
| `poster.svg` | 1600 × 900 | [`poster.png`](../poster.png) |
| `how-it-works.html` | 1200 × 601, drawn at double size | [`how-it-works-dark.png`](../how-it-works-dark.png), [`how-it-works-light.png`](../how-it-works-light.png) |
| `release-picture.html` | 1280 × 640 | none here: made for each bigger release |
| `organization-banner.svg` | 1680 × 600 | `assets/machinarchy-org-banner.png` in the `.github` repository |
| `icon-machinarchy.svg` | 1024 × 1024 | `assets/machinarchy-controller.png` in the `.github` repository |
| `icon-machinarchy-agent.svg` | 1024 × 1024 | `assets/machinarchy-agent.png` in the `.github` repository |
| `icon-machinarchy-helloworld.svg` | 1024 × 1024 | `assets/machinarchy-helloworld.png` in the `.github` repository |
| `app-icon.svg` | 1024 × 1024 | `web/public/`: `apple-touch-icon.png` (180), `icon-192.png`, `icon-512.png` |
| `app-icon-maskable.svg` | 1024 × 1024 | `web/public/icon-maskable-512.png`, with more space around for Android's round cut |

The icons in the `.github` repository are scaled to 512 × 512. A phone icon is made at 1024 × 1024 and then scaled to the size in its row, for example with `sips -z 180 180 apple-touch-icon.png`.

## Change the words

In the social preview, the poster and the banner, the words are the `<text>` and `<tspan>` elements at the end of the file. In `how-it-works.html` they are ordinary HTML, also at the end. The fonts are inside the file, so nothing needs installing. A longer line does not wrap: look at the result.

## Make a release picture

At the top of `release-picture.html`, change the version and one to three lines that say what a person can do now. Then make the PNG as below, with `--window-size=1280,640`, and use it in the release notes or a post. It is not kept in the repository.

## Make the PNG again

With Google Chrome on a Mac, from this folder. Give the size from the table:

```bash
"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" --headless \
  --hide-scrollbars --force-device-scale-factor=1 --default-background-color=00000000 \
  --window-size=1600,900 --screenshot="$PWD/../poster.png" "file://$PWD/poster.svg"
```

For `how-it-works.html`, use `--force-device-scale-factor=2` and `--window-size=1200,601`, and add `#light` to the end of the `file://` address for the light one.

The logo and Rivet are copies inside these drawings. When the logo changes, change it here too.

The fonts are Chakra Petch (© 2018 The Chakra Petch Project Authors) and Figtree (© 2022 The Figtree Project Authors), both under the [SIL Open Font License 1.1](https://openfontlicense.org).
