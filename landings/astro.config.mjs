// @ts-check
import { defineConfig } from "astro/config";
import sitemap from "@astrojs/sitemap";

// https://astro.build/config
export default defineConfig({
  site: "https://book-online.app",
  output: "static",
  outDir: "./dist",
  integrations: [sitemap()],
});
