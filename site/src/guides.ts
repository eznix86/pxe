import { readFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import type { Loader } from "astro/loaders";

const guides = [
  {
    id: "start",
    title: "Get started",
    file: "README.md",
    from: "## Install",
    until: "## Documentation",
    description: "Install pxe and boot the first computer.",
  },
  {
    id: "images",
    title: "Images",
    file: "docs/images.md",
    description: "The images that pxe can install, and what each one needs.",
  },
  {
    id: "boot",
    title: "Boot a computer",
    file: "docs/boot.md",
    description: "The terminal interface, prefill, and what to do when a computer does not boot.",
  },
  {
    id: "develop",
    title: "Develop",
    file: "docs/develop.md",
    description: "Build, test and release pxe.",
  },
] satisfies Guide[];

interface Guide {
  id: string;
  title: string;
  file: string;
  description: string;
  from?: string;
  until?: string;
}

export const guidePath = (id: string) => (id === "start" ? "docs/" : `docs/${id}/`);

function part(text: string, { file, title, from, until }: Guide): string {
  if (from === undefined || until === undefined) {
    if (!text.startsWith(`# ${title}\n`))
      throw new Error(`${file} does not start with "# ${title}"`);
    return text.slice(text.indexOf("\n"));
  }
  const start = text.indexOf(`\n${from}\n`);
  const end = text.indexOf(`\n${until}\n`);
  if (start < 0 || end < start) throw new Error(`${file} has no part from "${from}" to "${until}"`);
  return text.slice(start, end);
}

function withSiteLinks(text: string, file: string, base: string): string {
  return text.replace(/\]\((?!https?:|#)([^)#]+)(#[^)]*)?\)/g, (_, link: string, anchor = "") => {
    const target = new URL(link, `file:///${file}`).pathname.slice(1);
    const guide = guides.find((g) => g.file === target);
    if (!guide) throw new Error(`${file} links to ${link}, which is not on the site`);
    return `](${base}${guidePath(guide.id)}${anchor})`;
  });
}

export function guidesLoader(): Loader {
  return {
    name: "guides",
    async load(context) {
      const { store, config, watcher, logger } = context;
      const pathOf = (file: string) => fileURLToPath(new URL(`../${file}`, config.root));
      const loadAll = async () => {
        store.clear();
        for (const [order, guide] of guides.entries()) {
          const text = await readFile(pathOf(guide.file), "utf8");
          const body = withSiteLinks(part(text, guide), guide.file, config.base);
          const { id, title, description, file } = guide;
          const data = await context.parseData({ id, data: { order, title, description, file } });
          store.set({ id, data, body, rendered: await context.renderMarkdown(body) });
        }
      };
      await loadAll();
      const files = guides.map((guide) => pathOf(guide.file));
      watcher?.add(files);
      watcher?.on("change", (changed) => {
        if (files.includes(changed)) loadAll().catch((error: Error) => logger.error(error.message));
      });
    },
  };
}
