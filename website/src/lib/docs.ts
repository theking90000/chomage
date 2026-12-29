import { toString } from "hast-util-to-string";
import { VFile } from "vfile";
import { readFileSync, readdirSync, statSync } from "node:fs";
import path from "node:path";
import {
  remarkHeading,
  remarkStructure,
  remarkGfm,
  rehypeCode,
} from "fumadocs-core/mdx-plugins";
import { unified } from "unified";
import parse from "remark-parse";
import toHtml from "remark-rehype";
import { visit } from "unist-util-visit";
import { repository } from "./links";

const root = path.resolve(process.cwd(), "..");
const groups = {
  "The system": ["docs/README.md", "docs/distributions.md", "docs/changes.md"],
  "Your setup": [
    "docs/guides/machines.md",
    "docs/guides/network.md",
    "docs/guides/cluster.md",
    "docs/guides/access.md",
  ],
  "Resource API": [
    "docs/resources/README.md",
    ...readdirSync(path.join(root, "docs/resources"))
      .filter((name) => name.endsWith(".md") && name !== "README.md")
      .sort()
      .map((name) => "docs/resources/" + name),
  ],
};

const markdown = unified()
  .use(parse)
  .use(remarkGfm)
  .use(remarkHeading)
  .use(remarkStructure)
  .use(toHtml);
export const sections = Object.entries(groups).map(([group, files]) => ({
  group,
  pages: files.map((file) => {
    const url = "/" + file.replace(/\/README\.md$|\.md$/, "");
    const source = readFileSync(path.join(root, file), "utf8");
    const title = source.match(/^# (.+)/)?.[1];
    if (!title) throw new Error("Missing title in " + file);
    return { file, title, group, url, source };
  }),
}));
export const pages = sections.flatMap((section) => section.pages);
export type Page = (typeof pages)[number];

function resolveLink(page: Page, href: string) {
  if (!href || href.startsWith("#") || /^[a-z]+:/i.test(href)) return href;
  const [relative, hash] = href.split("#");
  const target = path.posix.join(path.posix.dirname(page.file), relative);
  const local = pages.find((p) => p.file === target);
  const suffix = hash ? "#" + hash : "";
  if (local) return local.url + suffix;
  const kind = statSync(path.join(root, target)).isDirectory()
    ? "tree"
    : "blob";
  return repository + "/" + kind + "/main/" + target + suffix;
}

export function readPage(page: Page) {
  const file = new VFile(page.source);
  const tree = markdown.runSync(markdown.parse(file), file);
  // Label stacked cells on narrow screens with the table's own headings.
  const labels: string[] = [];
  let column = 0;
  visit(tree, "element", (node) => {
    if (node.tagName === "table") labels.length = 0;
    if (node.tagName === "th") labels.push(toString(node));
    if (node.tagName === "tr") column = 0;
    if (node.tagName === "td") node.properties["data-label"] = labels[column++];
    if (node.tagName === "a" && typeof node.properties.href === "string")
      node.properties.href = resolveLink(page, node.properties.href);
  });
  return { tree, data: file.data };
}
export const highlight = unified().use(rehypeCode, {
  theme: "github-dark",
  icon: false,
});
