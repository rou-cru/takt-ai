import { defineConfig } from "@playwright/test";

/** Runs against the built site: `pnpm build` first. */
export default defineConfig({
  testDir: "tests/e2e",
  fullyParallel: true,
  use: { baseURL: "http://localhost:4322" },
  webServer: { command: "astro preview --port 4322 --ignore-lock", url: "http://localhost:4322", reuseExistingServer: false },
});
