# The website

The page at <https://machinarchy.github.io/machinarchy/> and, in `demo/` beside
it, a demo of the web UI to click through. Plain HTML, CSS and a little
JavaScript; nothing is loaded from other sites.

## Look at it

```sh
npm ci --prefix web        # once
site/build.sh
python3 -m http.server --directory site/dist 8000
```

Then open <http://localhost:8000>. That small server cannot give a part of a file,
so there the film starts from the beginning when you press one of its four steps;
on GitHub Pages it jumps.

## What is where

| | |
|---|---|
| `index.html`, `site.css`, `site.js` | The page. The colours are copied from [`docs/brand/tokens.css`](../docs/brand/tokens.css) |
| `404.html` | What GitHub shows for an address that does not exist |
| `hero.svg` | The picture at the top: [`poster.svg`](../docs/brand/assets/source/poster.svg) without its words |
| `media/` | The film of a run and pictures of the web UI, each for a dark and a light screen |
| `pictures.py` | Takes the pictures again, also those of the [user guide](../docs/user/web-ui.md), when the web UI looks different |
| `build.sh` | Puts all of it together in `site/dist`, with the logo and Rivet from `docs/brand`, the fonts from npm and the demo |
| `web/demo`, `web/src/demo` | The demo: the web UI itself, with a pretend server in the visitor's browser |

The pages say only what the server really does. When the README changes what
Machinarchy can or can't do yet, change `index.html` too.

## The demo

It has two stories. **Ask and approve:** olena asks for a restart and maria says yes
on her phone. **Fix a server** (`demo/#fix`): a server stopped answering, and its
page leads to the fix. The steps of both are in `web/src/demo/stage.ts`.

It is the web UI of this repository, built a second time by
`npm --prefix web run build:demo`. `web/src/demo/server.ts` answers its requests
from the made-up servers in `web/src/demo/data.ts`; nothing leaves the browser.
Runs, approvals, retries, host keys, adding a host and collecting its details
work. Any other button that would change something says that this is a demo. The
version it shows is the newest release, so its **Get the CLI** gives a real file.

A new page of the web UI that asks for something new needs an answer there: until
it has one, the demo shows an empty list. The types come from `web/src/api.ts`, so
a changed answer stops the build. The product never contains the demo.

## Hosting

[`site.yml`](../.github/workflows/site.yml) puts it on GitHub Pages after each
merge that changes the site, the web UI or the brand, and after each release. An
owner turns that on once:
**Settings → Pages → Source: GitHub Actions**.

For a domain of your own, set it on the same page and change the address in
`index.html` (`canonical`, `og:url`, `og:image`), `404.html` (`base`) and
`web/demo/index.html` (`og:image`).
