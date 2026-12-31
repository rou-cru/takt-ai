import { unified } from "@astrojs/markdown-remark";
import sitemap from "@astrojs/sitemap";
import svelte from "@astrojs/svelte";
import tailwindcss from "@tailwindcss/vite";
import { defineConfig } from "astro/config";
import { remarkDocLinks } from "./src/lib/doc-links";

export default defineConfig({
  site: "https://takt-ai.roura.xyz",
  trailingSlash: "never",
  build: { format: "file" },
  // Keeps the space between a word and the link on the next source line.
  compressHTML: true,
  integrations: [svelte(), sitemap()],
  markdown: { processor: unified({ remarkPlugins: [remarkDocLinks] }) },
  vite: {
    plugins: [tailwindcss()],
    // The site reads the logo, docs/ and the agent catalog from the repository.
    server: { fs: { allow: [".."] } },
  },
});
