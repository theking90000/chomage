import { toString } from "hast-util-to-string";
import { VFile } from "vfile";
import { existsSync, readFileSync, readdirSync, statSync } from "node:fs";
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
function guides(directory: string) {
  return [
    directory + "/README.md",
    ...readdirSync(path.join(root, directory), {
      encoding: "utf8",
      recursive: true,
    })
      .filter((name) => name.endsWith(".md") && name !== "README.md")
      .sort((a, b) => a.slice(0, -3).localeCompare(b.slice(0, -3), "en"))
      .map((name) => directory + "/" + name.split(path.sep).join("/")),
  ];
}

// Source paths stay relative to the repository for Markdown and GitHub links.
// Public paths remain stable when moving a guide out of the central docs tree.
const routes = new Map<string, string>();
const groups = {
  "Get started": ["docs/README.md", "docs/concepts/distribution.md"],
  CLI: guides("docs/cli"),
  Resources: guides("docs/resources"),
  Applications: guides("docs/applications"),
  Integrations: guides("docs/integrations"),
};

const applications = path.join(root, "applications");
const entries = existsSync(applications)
  ? readdirSync(applications, { withFileTypes: true })
  : [];
for (const entry of entries) {
  if (!entry.isDirectory()) continue;
  const dir = `applications/${entry.name}/docs`;
  if (!existsSync(path.join(root, dir, "README.md"))) continue;
  for (const file of guides(dir)) {
    const relative = file.slice(dir.length + 1);
    const resource = relative.startsWith("resources/");
    const route = resource
      ? `docs/resources/${entry.name}/${relative.slice("resources/".length)}`
      : `docs/applications/${entry.name}/${relative}`;
    routes.set(file, route);
    (resource ? groups.Resources : groups.Applications).push(file);
  }
}

const markdown = unified()
  .use(parse)
  .use(remarkGfm)
  .use(remarkHeading)
  .use(remarkStructure)
  .use(toHtml);
const sources = new Map<string, string>();
export const sections = Object.entries(groups).map(([group, files]) => {
  const pages = files.map((file) => {
    const route = routes.get(file) ?? file;
    const url = "/" + route.replace(/\/README\.md$|\.md$/, "");
    const previous = sources.get(url);
    if (previous)
      throw new Error(`Duplicate route ${url} in ${previous} and ${file}`);
    sources.set(url, file);
    const source = readFileSync(path.join(root, file), "utf8");
    const title = source.match(/^# (.+)/)?.[1];
    if (!title) throw new Error("Missing title in " + file);
    const owner = route.match(/^docs\/resources\/([^/]+)\//)?.[1];
    return { file, title, group, owner, url, source };
  });
  const local = pages.filter((p) => routes.has(p.file));
  if (local.length) {
    const [index, ...rest] = pages;
    rest.sort((a, b) => a.url.localeCompare(b.url, "en"));
    const links = local.map((p) => {
      const file = path.posix.relative(path.posix.dirname(index.file), p.file);
      return `- [${p.title}](${file})`;
    });
    index.source +=
      "\n## Independent applications\n\n" + links.sort().join("\n");
    return { group, pages: [index, ...rest] };
  }
  return { group, pages };
});
export const pages = sections.flatMap((section) => section.pages);
export type Page = (typeof pages)[number];

// The guides still reference platform sources removed in 8854aab.
const platformRevision = "300a158e2b1867d0486b99550f97833b9a6e7cd7";

function resolveLink(page: Page, href: string) {
  if (!href || href.startsWith("#") || /^[a-z]+:/i.test(href)) return href;
  const [relative, hash] = href.split("#");
  const target = path.posix.join(path.posix.dirname(page.file), relative);
  const local = pages.find((p) => p.file === target);
  const suffix = hash ? "#" + hash : "";
  if (local) return local.url + suffix;
  if (
    /^(applications|infrastructure|integrations|tests)\//.test(target) &&
    !existsSync(path.join(root, target))
  ) {
    const kind = target.endsWith("/") ? "tree" : "blob";
    return `${repository}/${kind}/${platformRevision}/${target}${suffix}`;
  }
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
