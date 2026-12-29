import tailwindcss from "@tailwindcss/vite";
import { defineConfig } from "astro/config";

export default defineConfig({
  site: "https://eznix86.github.io",
  base: "/pxe/",
  trailingSlash: "always",
  markdown: { syntaxHighlight: false },
  vite: { plugins: [tailwindcss()] },
});
