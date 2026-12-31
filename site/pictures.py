#!/usr/bin/env python3
"""Takes the pictures of the web UI again: for the website and for the user guide.

They show the demo, so nothing in them is real. Run site/build.sh first. Needs
Python with two packages and a browser:

    pip install playwright pillow
    playwright install chromium
"""
import functools
import http.server
import io
import json
import pathlib
import re
import threading

from PIL import Image
from playwright.sync_api import sync_playwright

ROOT = pathlib.Path(__file__).resolve().parent.parent
DEMO = ROOT / "site/dist/demo"
RUN = {
    "template": {"ref": "restart-service", "revision": 2, "values": {"service": "nginx"}},
    "targets": {"include": ["web-01", "web-02", "web-03"]},
    "reason": "New certificate",
}


# The run of the pictures: a restart that did not work on one of three hosts.
RESTART = re.compile("nginx.*Partly failed", re.S)


class Quiet(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *_):
        pass


def take(browser, address, theme):
    def window(width=1080, height=720, who="olena"):
        page = browser.new_context(viewport={"width": width, "height": height}, color_scheme=theme, device_scale_factor=2, reduced_motion="reduce").new_page()
        page.goto(f"{address}/app.html?who={who}")
        page.get_by_role("heading", name="Hosts").first.wait_for()
        page.wait_for_timeout(500)
        return page

    def go(page, place, row=None):
        """Opens a page and, there, the first link of the first row with this text."""
        page.evaluate("place => { location.hash = place }", place)
        page.wait_for_timeout(500)
        if row:
            page.get_by_role("main").get_by_role("row", name=row).first.get_by_role("link").first.click()
            page.wait_for_timeout(500)

    def keep(page, name, area=None, site=False):
        page.wait_for_timeout(300)
        shot = Image.open(io.BytesIO(page.screenshot(clip=area and dict(zip(("x", "y", "width", "height"), area))))).convert("RGB")
        if site:
            shot.save(ROOT / f"site/media/{name}-{theme}.webp", quality=88, method=6)
        else:
            shot.quantize(128, dither=Image.Dither.NONE).save(ROOT / f"docs/user/pictures/{name}-{theme}.png", optimize=True)

    # ---- The website: the page without the menu
    page = window(900, 760)
    part = (249, 57, 651, 460)
    go(page, "/plans", "web-nginx")
    keep(page, "plan", part, site=True)
    go(page, "/hosts", "edge-kharkiv-02")
    keep(page, "host", part, site=True)
    go(page, "/runs", RESTART)
    keep(page, "run", part, site=True)

    # ---- The user guide
    page = window()
    keep(page, "hosts")
    page.get_by_role("button", name="Check the key").first.click()
    keep(page, "check-key")
    page.keyboard.press("Escape")
    page.get_by_role("button", name="Add host").click()
    page.get_by_label("Name").first.fill("web-04")
    page.get_by_label("Address").first.fill("10.0.4.14")
    keep(page, "add-host")
    page.keyboard.press("Escape")
    page.get_by_placeholder("Filter: web, role=web").fill("web")
    for host in ("web-01", "web-02", "web-03"):
        page.get_by_role("checkbox", name=host).first.check()
    page.get_by_role("button", name="Run on 3 hosts").click()
    page.get_by_label("Command or template").fill("systemctl restart nginx")
    page.get_by_label("Why (optional)").fill("New certificate")
    page.get_by_text("Needs approval", exact=True).wait_for()
    keep(page, "run-window")
    page.keyboard.press("Escape")
    go(page, "/runs", RESTART)
    keep(page, "run-failed")
    go(page, "/plans", "web-nginx")
    keep(page, "plan")
    page.keyboard.press("Control+k")
    page.keyboard.type("web")
    keep(page, "search")
    page = window(1280, 860)
    go(page, "/hosts", "web-02")
    keep(page, "host")
    page.set_viewport_size({"width": 1280, "height": 740})
    go(page, "/settings/members")
    keep(page, "members")

    # A new server: no hosts, no runs and one person.
    page = window()
    page.evaluate("""() => {
        const answer = demo.answer.bind(demo);
        demo.answer = (who, method, url, text) => url.endsWith("/members") ? { status: 200, body: [{ id: 2, username: "olena", role: "owner" }] } : answer(who, method, url, text);
        demo.hosts.length = demo.runs.length = 0;
        dispatchEvent(new Event("visibilitychange"));
    }""")
    page.get_by_role("button", name="Your account").click()
    page.get_by_text("Setup guide").click()
    keep(page, "welcome")

    page = window(390, 760, "maria")
    page.evaluate("run => { demo.answer('olena', 'POST', '/api/v1/managed/operations', run) }", json.dumps(RUN))
    go(page, "/approvals")
    keep(page, "approve-phone")


def main():
    if not (DEMO / "app.html").exists():
        raise SystemExit("Run site/build.sh first.")
    (ROOT / "docs/user/pictures").mkdir(exist_ok=True)
    server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), functools.partial(Quiet, directory=DEMO))
    threading.Thread(target=server.serve_forever, daemon=True).start()
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch()
        for theme in ("dark", "light"):
            take(browser, f"http://127.0.0.1:{server.server_port}", theme)
        browser.close()


main()
