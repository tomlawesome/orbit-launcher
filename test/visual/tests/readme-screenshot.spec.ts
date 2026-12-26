import { test, expect, Page } from "@playwright/test";
import { ChildProcess } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { findFreePort, startTtyd } from "../lib/terminal";

// #373: retakes the README's menu picture. Skipped unless
// scripts/readme-screenshot.sh sets ORBIT_README_SCREENSHOT, so `npm test` and
// CI never run it or touch docs/images. The script builds the binary with the
// release flags and passes it (ORBIT_README_BINARY) and the output path
// (ORBIT_README_OUT).
test.skip(!process.env.ORBIT_README_SCREENSHOT, "run it through scripts/readme-screenshot.sh");

// ORBIT_README_ONLY is "menu", "update" or empty (both): the script's mode.
const only = process.env.ORBIT_README_ONLY ?? "";

// A fixed, empty folder: the screen shows the folder it acts on.
const folder = "/tmp/orbit-readme";

// A 1960x1120 window at scale 1 with a 32px font, clipped to 1940x1120: the
// same 100x30 terminal and 1940x1120 PNG as a 980x560 window at scale 2 with a
// 16px font. Playwright's scale-2 emulation is not used because headless
// Chromium then draws xterm.js at twice the size, so only a quarter of the
// screen lands in the picture.
test.use({ viewport: { width: 1960, height: 1120 }, deviceScaleFactor: 1 });

let ttyd: ChildProcess;
let port: number;

test.beforeAll(async () => {
  if (only === "update") return;
  const bin = process.env.ORBIT_README_BINARY;
  if (!bin) throw new Error("ORBIT_README_BINARY is not set");
  fs.rmSync(folder, { recursive: true, force: true });
  fs.mkdirSync(folder, { recursive: true });
  port = await findFreePort();
  // 100x30 terminal: fontSize 32 in a 1960x1120 window.
  ttyd = await startTtyd(port, bin, folder, [
    "-t", "fontSize=32",
    "-t", 'theme={"background":"#05070d"}',
  ]);
});

test.afterAll(() => {
  ttyd?.kill();
});

// capture waits until the screen stops changing (two captures in a row
// alike) and writes that picture to out.
async function capture(page: Page, clip: { x: number; y: number; width: number; height: number }, out: string) {
  let prev = await page.screenshot({ clip });
  const deadline = Date.now() + 15_000;
  for (;;) {
    await page.waitForTimeout(500);
    const next = await page.screenshot({ clip });
    if (next.equals(prev)) {
      fs.mkdirSync(path.dirname(out), { recursive: true });
      fs.writeFileSync(out, next);
      return;
    }
    prev = next;
    if (Date.now() > deadline) throw new Error("the screen never stopped changing");
  }
}

test("retake the README menu picture", async ({ page }) => {
  test.skip(only === "update", "update picture only");
  const out = process.env.ORBIT_README_OUT;
  if (!out) throw new Error("ORBIT_README_OUT is not set");
  await page.goto(`http://127.0.0.1:${port}`);
  await expect(page.locator(".xterm-screen")).toBeVisible();

  await capture(page, { x: 0, y: 0, width: 1940, height: 1120 }, out);
});

// #388: the Update confirmation. The launcher runs in a throwaway folder that
// looks installed (an .env-orbit and a compose file, which is all Detect
// reads), and a stub install.sh answers its --plan run with an `update plan`
// line of example values, so nothing touches Docker or the network. A 1294x1120
// window at a 32px font is a 66x30 terminal, the old picture's size. The
// script has checked the folder is absent; only what this test made is removed.
test("retake the README update picture", async ({ page }) => {
  test.skip(only === "menu", "menu picture only");
  const out = process.env.ORBIT_README_UPDATE_OUT;
  const bin = process.env.ORBIT_README_BINARY;
  const dir = process.env.ORBIT_README_UPDATE_DIR;
  if (!out || !bin || !dir) throw new Error("ORBIT_README_UPDATE_OUT, _BINARY and _UPDATE_DIR must be set");
  const stub = path.resolve(__dirname, "../fixtures/install-plan.sh");
  await page.setViewportSize({ width: 1294, height: 1120 });
  fs.mkdirSync(dir); // not recursive: an existing folder is not ours to use
  let proc: ChildProcess | undefined;
  try {
    fs.writeFileSync(path.join(dir, ".env-orbit"), "APP_URL=https://orbit.home.example\nORBIT_IMAGE=ghcr.io/tomlawesome/orbit@sha256:0000example\n");
    fs.writeFileSync(path.join(dir, "docker-compose.yml"), "name: orbit\nservices: {}\n");
    const updatePort = await findFreePort();
    proc = await startTtyd(updatePort, bin, dir, ["-t", "fontSize=32", "-t", 'theme={"background":"#05070d"}'], {
      ORBIT_LAUNCHER_INSTALL_SCRIPT_PATH: stub,
      ORBIT_README_UPDATE_DIR: dir,
    });
    await page.goto(`http://127.0.0.1:${updatePort}`);
    await expect(page.locator(".xterm-screen")).toBeVisible();
    // A detected deployment preselects Update on the menu: Enter opens the plan run.
    await expect.poll(() => screenText(page), { timeout: 15_000 }).toContain("Update");
    await page.keyboard.press("Enter");
    await expect.poll(() => screenText(page), { timeout: 15_000 }).toContain("Backup to");
    await capture(page, { x: 0, y: 0, width: 1294, height: 1120 }, out);
  } finally {
    proc?.kill();
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

// screenText is what xterm.js holds on screen (ttyd exposes window.term).
async function screenText(page: Page): Promise<string> {
  return page.evaluate(() => {
    const term = (window as any).term;
    const buf = term.buffer.active;
    const rows: string[] = [];
    for (let i = 0; i < term.rows; i++) rows.push(buf.getLine(buf.viewportY + i)?.translateToString(true) ?? "");
    return rows.join("\n");
  });
}
