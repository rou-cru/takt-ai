import svelte from "@astrojs/svelte";
import tailwindcss from "@tailwindcss/vite";
import { defineConfig } from "astro/config";

export default defineConfig({
  site: "https://takt-ai.roura.xyz",
  trailingSlash: "never",
  build: { format: "file" },
  integrations: [svelte()],
  vite: {
    plugins: [tailwindcss()],
    // The site reads the logo, docs/ and the agent catalog from the repository.
    server: { fs: { allow: [".."] } },
  },
});
