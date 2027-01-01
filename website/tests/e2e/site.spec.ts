import { readdirSync } from "node:fs";
import AxeBuilder from "@axe-core/playwright";
import { expect, test } from "@playwright/test";

const ORIGIN = "https://takt-ai.roura.xyz";
const AGENTS = readdirSync(new URL("../../../takt/catalog/assets/agents", import.meta.url));
const PAGES = [
  "/",
  "/crew",
  "/how-it-works",
  "/install",
  "/docs/cli",
  "/docs/environment",
  "/docs/maintenance",
  "/changelog",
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

    test("has working internal links, spaced from the text around them", async ({ page, request }) => {
      await page.goto(path);
      const links = await page.locator("a[href]").evaluateAll((anchors) =>
        anchors.map((anchor) => ({
          href: anchor.getAttribute("href") ?? "",
          glued: /\w$/.test(anchor.previousSibling?.textContent ?? "") && /^\w/.test(anchor.textContent ?? ""),
        })),
      );
      expect(links.filter(({ glued }) => glued)).toEqual([]);
      for (const href of new Set(links.map((link) => link.href))) {
        const target = new URL(href, page.url());
        if (target.origin !== new URL(page.url()).origin) continue;
        const response = await request.get(target.pathname);
        expect(response.status(), href).toBe(200);
        const id = decodeURIComponent(target.hash.slice(1));
        if (id) expect(await response.text(), href).toContain(`id="${id}"`);
      }
    });

    test("is accessible and fits a phone", async ({ page }) => {
      await page.emulateMedia({ reducedMotion: "reduce" });
      await page.setViewportSize({ width: 390, height: 844 });
      await page.goto(path);
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
      expect(overflow).toBeLessThanOrEqual(0);
      const { violations } = await new AxeBuilder({ page }).analyze();
      expect(violations.map(({ id, nodes }) => `${id}: ${nodes[0]?.html}`)).toEqual([]);
    });
  });
}

test("the crew page lists every agent of the catalog", async ({ page }) => {
  await page.goto("/crew");
  for (const id of AGENTS) await expect(page.getByText(id, { exact: true })).toBeVisible();
  await expect(page.locator("main li")).toHaveCount(AGENTS.length);
});

test("install methods are reachable by keyboard", async ({ page }) => {
  await page.goto("/install");
  await page.getByRole("tab", { name: "Script" }).focus();
  await page.keyboard.press("ArrowRight");
  await expect(page.getByRole("tab", { name: "Homebrew" })).toBeFocused();
  await expect(page.getByRole("tabpanel", { name: "Homebrew" })).toBeVisible();
  await page.keyboard.press("End");
  await expect(page.getByRole("tabpanel", { name: "Go" })).toContainText("go install");
});

test("the install page separates the three ways to run Takt AI", async ({ page }) => {
  await page.goto("/install");
  await expect(page.locator("#local").getByRole("tablist", { name: "Install method" })).toBeVisible();
  await expect(page.locator("#container")).toContainText("docker run");
  await expect(page.locator("#kubernetes")).toContainText("helm install");
});

test("the example run can be paused", async ({ page }) => {
  await page.goto("/");
  const run = page.locator("figure");
  await expect(run.locator(".unit.running")).not.toHaveCount(0);
  await run.getByRole("button", { name: "Pause" }).click();
  await expect(run.getByRole("button", { name: "Play" })).toBeVisible();
  const beat = await run.locator("p").textContent();
  const looping = await page.evaluate(
    () =>
      document
        .getAnimations()
        .filter(({ effect, playState }) => effect?.getTiming().iterations === Infinity && playState === "running").length,
  );
  expect(looping).toBe(0);
  await page.waitForTimeout(2500); // Longer than one beat of the run.
  await expect(run.locator("p")).toHaveText(beat ?? "");
});

test("with reduced motion the example run shows its result", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto("/");
  await expect(page.getByText("Done. Your files changed only after verification.")).toBeVisible();
});

test("crawlers get the sitemap, and unknown pages a 404", async ({ request }) => {
  expect(await (await request.get("/robots.txt")).text()).toContain(`Sitemap: ${ORIGIN}/sitemap-index.xml`);
  const sitemap = await (await request.get("/sitemap-0.xml")).text();
  const listed = [...sitemap.matchAll(/<loc>(.*?)<\/loc>/g)].map(([, url = ""]) => new URL(url).href);
  expect(listed.sort()).toEqual(PAGES.map((path) => new URL(path, ORIGIN).href).sort());
  expect((await request.get("/nothing-here")).status()).toBe(404);
});
