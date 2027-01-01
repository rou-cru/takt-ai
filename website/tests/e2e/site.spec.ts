import { readdirSync } from "node:fs";
import AxeBuilder from "@axe-core/playwright";
import { expect, test } from "@playwright/test";
import { RUNS } from "../../src/data/example-run";
import { INSTALL_METHODS } from "../../src/data/install";

const ORIGIN = "https://takt-ai.roura.xyz";
const AGENTS = readdirSync(new URL("../../../takt/catalog/assets/agents", import.meta.url));
const PAGES = [
  "/",
  "/crew",
  "/how-it-works",
  "/ai-factory",
  "/install",
  "/docs/cli",
  "/docs/environment",
  "/docs/maintenance",
];

for (const path of PAGES) {
  test.describe(path, () => {
    test("describes itself to search engines", async ({ page }) => {
      const response = await page.goto(path);
      expect(response?.status()).toBe(200);
      await expect(page.locator('link[rel="canonical"]')).toHaveAttribute("href", new URL(path, ORIGIN).href);
      await expect(page.locator('meta[property="og:image"]')).toHaveAttribute("content", `${ORIGIN}/og.png`);
      const description = await page.locator('meta[name="description"]').getAttribute("content");
      expect(description?.length).toBeGreaterThan(50);
      expect(description?.length).toBeLessThanOrEqual(165);
      await expect(page.locator("h1")).toHaveCount(1);
      const schema = JSON.parse((await page.locator('script[type="application/ld+json"]').textContent()) ?? "");
      expect(schema["@graph"].length).toBeGreaterThan(0);
    });

    test("keeps space between prose and links", async ({ page }) => {
      await page.goto(path);
      const glued = await page.locator("a[href]:visible").evaluateAll((anchors) => {
        const words = new Intl.Segmenter("en", { granularity: "word" });
        return anchors.filter((anchor) => {
          let previous = anchor.previousSibling;
          // Hydration comments have textContent, but do not render text.
          while (previous?.nodeType === Node.COMMENT_NODE) previous = previous.previousSibling;
          if (previous?.nodeType !== Node.TEXT_NODE) return false;
          const before = previous.textContent ?? "";
          const word = words.segment(before + (anchor.textContent ?? "")).containing(before.length);
          return word?.isWordLike && word.index < before.length;
        }).map((anchor) => anchor.getAttribute("href"));
      });
      expect(glued).toEqual([]);
    });

    test("has working internal links and fragments", async ({ page, request }) => {
      await page.goto(path);
      const links = await page.locator("a[href]").evaluateAll((anchors) =>
        anchors.map((anchor) => anchor.getAttribute("href") ?? ""),
      );
      for (const href of new Set(links)) {
        const target = new URL(href, page.url());
        if (target.origin !== new URL(page.url()).origin) continue;
        const response = await request.get(target.pathname);
        expect(response.status(), href).toBe(200);
        const id = decodeURIComponent(target.hash.slice(1));
        if (id) expect(await response.text(), href).toContain(`id="${id}"`);
      }
    });
  });
}

for (const path of [...PAGES, "/nothing-here"]) {
  test(`${path} fits phones, tablets and desktops and passes axe`, async ({ page }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.setViewportSize({ width: 320, height: 844 });
    await page.goto(path);
    await expect(page.locator("h1")).toBeVisible();
    for (const width of [320, 390, 768, 1023, 1024, 1279, 1280, 1440]) {
      await page.setViewportSize({ width, height: 844 });
      const overflow = await page.evaluate(async () => {
        await document.fonts.ready;
        return document.documentElement.scrollWidth - innerWidth;
      });
      expect(overflow, `${width}px`).toBeLessThanOrEqual(0);
      if (width === 390 || width === 1440) {
        const { violations } = await new AxeBuilder({ page }).analyze();
        expect(violations.map(({ id, nodes }) => `${id}: ${nodes[0]?.html}`), `${width}px`).toEqual([]);
      }
    }
  });
}

test("the crew page lists every agent of the catalog", async ({ page }) => {
  await page.goto("/crew");
  for (const id of AGENTS) await expect(page.getByText(id, { exact: true })).toBeVisible();
  await expect(page.locator("main li")).toHaveCount(AGENTS.length);
});

test("all install methods work by keyboard and copy one complete block", async ({ page, context }) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/install");
  const first = page.getByRole("tab", { name: "Script" });
  await expect(first).toBeEnabled();
  await first.focus();
  for (const method of INSTALL_METHODS) {
    const tab = page.getByRole("tab", { name: method.label });
    await expect(tab).toBeFocused();
    const panel = page.getByRole("tabpanel", { name: method.label });
    await expect(panel).toBeVisible();
    await expect(panel.getByRole("button")).toHaveCount(1);
    await panel.getByRole("button").click();
    await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe(method.commands.join("\n"));
    await tab.press("ArrowRight");
  }
  await expect(first).toBeFocused();
  await first.press("End");
  await expect(page.getByRole("tabpanel", { name: "Kubernetes" })).toContainText("helm install");
});

test("the TUI showcase switches views by keyboard", async ({ page }) => {
  await page.goto("/");
  const menu = page.getByRole("tab", { name: "Control menu" });
  await expect(menu).toBeEnabled();
  await menu.scrollIntoViewIfNeeded();
  const captures = () => page.evaluate(() => performance.getEntriesByType("resource")
    .map((entry) => entry.name).filter((name) => name.includes("/tui-")));
  await expect.poll(captures).toHaveLength(1);
  await menu.focus();
  await page.keyboard.press("ArrowRight");
  await expect(page.getByRole("tab", { name: "Assign models" })).toBeFocused();
  await expect(page.getByRole("tabpanel", { name: "Assign models" })).toBeVisible();
  await expect.poll(captures).toHaveLength(2);
});

test("the hero work graph animates naturally without media controls", async ({ page }) => {
  await page.goto("/");
  const run = page.locator("section").first().locator("figure");
  await expect(run.getByRole("button")).toHaveCount(0);
  await expect(run.locator(".unit.running")).not.toHaveCount(0);
  const toggle = run.getByRole("checkbox", { name: "Animate example run" });
  const spinner = run.locator(".unit.running circle").first();
  await run.click();
  await expect(toggle).not.toBeChecked();
  await expect(spinner).toHaveCSS("animation-play-state", "paused");
  await toggle.press("Space");
  await expect(spinner).toHaveCSS("animation-play-state", "running");
  await page.locator("footer").scrollIntoViewIfNeeded();
  await expect(spinner).toHaveCSS("animation-play-state", "paused");
  await run.scrollIntoViewIfNeeded();
  await expect(spinner).toHaveCSS("animation-play-state", "running");
  await page.emulateMedia({ reducedMotion: "reduce" });
  await expect(toggle).toHaveCount(0);
  await expect(run.locator(".unit.done")).toHaveCount(RUNS[0].units.length);
});

test("with reduced motion the hero work graph shows its completed state", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto("/");
  const run = page.locator("section").first().locator("figure");
  await expect(run.locator(".unit.running")).toHaveCount(0);
  await expect(run.locator(".unit.done")).toHaveCount(RUNS[0].units.length);
});

test("crawlers get the sitemap, and unknown pages a 404", async ({ request }) => {
  expect(await (await request.get("/robots.txt")).text()).toContain(`Sitemap: ${ORIGIN}/sitemap-index.xml`);
  const sitemap = await (await request.get("/sitemap-0.xml")).text();
  const listed = [...sitemap.matchAll(/<loc>(.*?)<\/loc>/g)].map(([, url = ""]) => new URL(url).href);
  expect(listed.sort()).toEqual(PAGES.map((path) => new URL(path, ORIGIN).href).sort());
  expect((await request.get("/nothing-here")).status()).toBe(404);
});

test("the reference for agents links to the published docs and repository", async ({ request }) => {
  const index = await request.get("/llms.txt");
  const full = await request.get("/llms-full.txt");
  expect(index.ok()).toBe(true);
  expect(full.ok()).toBe(true);
  const links = await index.text();
  for (const path of [...PAGES.slice(1), "/llms-full.txt"]) {
    expect(links).toContain(`(${ORIGIN}${path})`);
  }
  const docs = await full.text();
  for (const target of [
    `${ORIGIN}/docs/environment`,
    `${ORIGIN}/docs/cli`,
    "https://github.com/rou-cru/takt-ai/blob/main/SECURITY.md#verifying-releases",
    "https://github.com/rou-cru/takt-ai/blob/main/deploy/workspace/README.md",
  ]) {
    expect(docs).toContain(`(${target})`);
  }
});

for (const path of ["/", "/install", "/ai-factory"]) {
  test(`${path} omits dense media until it fits, including on resize`, async ({ page }) => {
    const assets: string[] = [];
    page.on("request", (request) => {
      if (["image", "script"].includes(request.resourceType())) {
        assets.push(new URL(request.url()).pathname);
      }
    });
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(path);
    await page.locator("footer").scrollIntoViewIfNeeded();
    for (const width of [390, 1023, 1024, 1279, 1280, 390]) {
      await page.setViewportSize({ width, height: 844 });
      const gallery = width >= 1024;
      const diagrams = width >= 1280;
      if (path === "/") {
        await expect(page.getByRole("heading", { name: "Ready in five minutes" })).toBeVisible();
        await expect(page.getByRole("tablist")).toBeVisible({ visible: gallery });
        await expect(page.getByAltText("Inside OpenCode", { exact: false })).toBeVisible({ visible: diagrams });
        await expect(page.locator("main figure").first()).toBeVisible();
      } else if (path === "/install") {
        await expect(page.getByText("Preview before writing")).toBeVisible({ visible: gallery });
        await expect(page.locator("main img")).toBeVisible({ visible: gallery });
        await expect(page.getByRole("tablist")).toBeVisible();
      } else {
        await expect(page.getByText("Read the diagram", { exact: false })).toBeVisible({ visible: diagrams });
        await expect(page.locator("main figure:visible")).toHaveCount(diagrams ? 2 : 0);
        await expect(page.getByRole("heading", { name: "Control plane" })).toBeVisible();
      }
      if (width === 1023) {
        const hiddenMedia = ["tui-", "meta-harness.", "TuiShowcase.", "AiFactoryArchitecture.", "ZeroSecretBoundary."];
        expect(assets.filter((asset) => hiddenMedia.some((name) => asset.includes(name)))).toEqual([]);
      }
    }
  });
}

test("desktop diagrams highlight connections by focus and respect motion changes", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/ai-factory");
  const portal = page.getByRole("group", { name: "Developer Portal:" });
  await expect(portal).toHaveAttribute("tabindex", "0");
  await portal.focus();
  await expect(portal).toBeFocused();
  await expect(page.locator("g.linked")).toHaveAccessibleName("Fleet Provisioner: Crossplane · GitOps Helm");
  await page.keyboard.press("Tab");
  await expect(page.getByRole("group", { name: "Fleet Provisioner:" })).toBeFocused();
  const allowed = page.getByRole("group", { name: "Allowed path:" });
  await allowed.focus();
  await expect(allowed).toBeFocused();
  const animations = () => page.evaluate(() => document.getAnimations().length);
  await expect.poll(animations).toBeGreaterThan(0);
  await page.emulateMedia({ reducedMotion: "reduce" });
  await expect.poll(animations).toBe(0);
});
