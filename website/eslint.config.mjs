import js from "@eslint/js";
import astro from "eslint-plugin-astro";
import svelte from "eslint-plugin-svelte";
import { defineConfig } from "eslint/config";
import tseslint from "typescript-eslint";

export default defineConfig(
  { ignores: ["dist/", ".astro/", "test-results/", "playwright-report/"] },
  js.configs.recommended,
  ...tseslint.configs.recommended,
  ...svelte.configs.recommended,
  ...astro.configs.recommended,
  { files: ["**/*.svelte"], languageOptions: { parserOptions: { parser: tseslint.parser } } },
  // TypeScript already reports undefined names, and knows the runtime globals.
  { rules: { "no-undef": "off" } },
);
