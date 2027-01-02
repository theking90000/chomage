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
function application(name: string) {
  const dir = "docs/applications/" + name;
  return [
    dir + "/README.md",
    ...readdirSync(path.join(root, dir))
      .filter((file) => file.endsWith(".md") && file !== "README.md")
      .sort()
      .map((file) => dir + "/" + file),
  ];
}

const groups = {
  Chomage: ["docs/README.md", "docs/setup.md", "docs/packages.md"],
  Infrastructure: [
    "docs/machines.md",
    "docs/networking.md",
    "docs/storage.md",
    "docs/credentials.md",
  ],
  Management: [
    "docs/init-example.md",
    "docs/distributions.md",
    "docs/access.md",
  ],
  Applications: [
    "docs/applications/README.md",
    application("edge"),
    application("dns"),
    application("certs"),
    application("ingress"),
    application("sso"),
    application("storage"),
    application("portable-storage"),
    application("remote-storage"),
    application("backup"),
    application("backup-scheduler"),
    application("git-watch"),
    "docs/applications/git-editor.md",
    "docs/applications/auto-updater.md",
    "docs/applications/metrics-server.md",
    "docs/applications/metrics.md",
    "docs/applications/node-exporter.md",
    "docs/applications/kube-state-metrics.md",
    application("grafana"),
  ],
  Reference: ["docs/commands.md"],
  "Resource API": [
    "docs/resources/README.md",
    ...readdirSync(path.join(root, "docs/resources"), {
      recursive: true,
      encoding: "utf8",
    })
      .filter((name) => name.endsWith(".md") && name !== "README.md")
      .sort((a, b) => a.slice(0, -3).localeCompare(b.slice(0, -3), "en"))
      .map((name) => "docs/resources/" + name.split(path.sep).join("/")),
  ],
};

const markdown = unified()
  .use(parse)
  .use(remarkGfm)
  .use(remarkHeading)
  .use(remarkStructure)
  .use(toHtml);
function loadPage(file: string, group: string) {
  const url = "/" + file.replace(/\/README\.md$|\.md$/, "");
  const source = readFileSync(path.join(root, file), "utf8");
  const title = source.match(/^# (.+)/)?.[1];
  if (!title) throw new Error("Missing title in " + file);
  const domain = file.match(/^docs\/resources\/([^/]+)\//)?.[1];
  return { file, title, group, domain, url, source };
}

export type Page = ReturnType<typeof loadPage>;
export const sections = Object.entries(groups).map(([group, entries]) => ({
  group,
  items: entries.map((entry) =>
    Array.isArray(entry)
      ? entry.map((file) => loadPage(file, group))
      : loadPage(entry, group),
  ),
}));
export const pages = sections.flatMap((section) => section.items.flat());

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
  // Keep the declarative alternative available without interrupting the CLI example.
  for (const [i, node] of tree.children.entries()) {
    if (node.type !== "element" || node.tagName !== "pre") continue;
    const code = node.children[0];
    if (code?.type !== "element" || code.data?.meta !== "package") continue;
    tree.children[i] = {
      type: "element",
      tagName: "details",
      properties: {},
      children: [
        {
          type: "element",
          tagName: "summary",
          properties: {},
          children: [{ type: "text", value: "Package declaration" }],
        },
        node,
      ],
    };
  }
  return { tree, data: file.data };
}
export const highlight = unified().use(rehypeCode, {
  theme: "github-dark",
  icon: false,
});
