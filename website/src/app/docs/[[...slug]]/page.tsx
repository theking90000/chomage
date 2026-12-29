import Link from "next/link";
import { Fragment } from "react";
import { notFound } from "next/navigation";
import { toJsx } from "fumadocs-core/utils/hast-to-jsx";
import { Brand } from "@/sections/overview/Brand";
import { Icon } from "@/components/Icon";
import { repository } from "@/lib/links";
import { sections, pages, readPage, highlight, type Page } from "@/lib/docs";
import { CodeBlock, Search } from "../Controls";
import "../docs.css";

export const dynamicParams = false;
export function generateStaticParams() {
  return pages.map((page) => ({ slug: page.url.split("/").slice(2) }));
}
type Props = { params: Promise<{ slug?: string[] }> };
async function current({ params }: Props) {
  const { slug = [] } = await params;
  return (
    pages.find((p) => p.url === ["/docs", ...slug].join("/")) ?? notFound()
  );
}
export async function generateMetadata(props: Props) {
  const page = await current(props);
  return {
    title: page.title + " · Chomage Docs",
    alternates: { canonical: page.url },
  };
}
export default async function Documentation(props: Props) {
  const page = await current(props);
  const index = pages.indexOf(page);
  const previous = pages[index - 1],
    next = pages[index + 1];
  const { tree, data } = readPage(page);
  const toc = data.toc?.filter((item) => item.depth === 2);
  function navLink(p: Page, label = p.title) {
    return (
      <a
        key={p.url}
        href={p.url}
        aria-current={page === p ? "page" : undefined}
      >
        {label}
      </a>
    );
  }
  const navigation = sections.map(({ group, items }) => (
    <details
      key={group}
      open={group !== "Resource API" || page.group === group}
    >
      <summary>{group}</summary>
      {items.map((item, i) => {
        if (Array.isArray(item)) {
          const [guide, ...resources] = item;
          return (
            <div key={guide.url} role="group" aria-label={guide.title}>
              {navLink(guide)}
              <div className="app-resources">
                {resources.map((resource) => navLink(resource))}
              </div>
            </div>
          );
        }
        const previous = items[i - 1];
        return (
          <Fragment key={item.url}>
            {item.domain &&
              (Array.isArray(previous) || item.domain !== previous?.domain) && (
                <strong>{item.domain}</strong>
              )}
            {navLink(
              item,
              item.url === "/docs"
                ? "Introduction"
                : item.file.endsWith("/README.md")
                  ? "Overview"
                  : item.title,
            )}
          </Fragment>
        );
      })}
    </details>
  ));
  return (
    <div className="docs">
      <a href="#article" className="btn skip-link">
        Skip to content
      </a>
      <header>
        <div className="spread">
          <div className="row">
            <Brand href="/" />
            <Link prefetch={false} className="docs-label" href="/docs">
              Docs
            </Link>
          </div>
          <Search />
          <a href={repository} aria-label="GitHub" className="row">
            <Icon name="git" />
            <span>GitHub</span>
          </a>
        </div>
      </header>
      <div className="docs-grid">
        <nav className="sidebar" aria-label="Documentation">
          {navigation}
        </nav>
        <details className="mobile-nav">
          <summary>Browse docs</summary>
          <nav>{navigation}</nav>
        </details>
        <main id="article">
          <div className="trail">
            {page.domain ?? page.group} <span>/</span> {page.title}
          </div>
          <article>
            {toJsx(await highlight.run(tree), {
              components: {
                pre: (props) => (
                  <CodeBlock>
                    <pre {...props} />
                  </CodeBlock>
                ),
                table: (props) => (
                  <div className="table-scroll">
                    <table {...props} />
                  </div>
                ),
              },
            })}
          </article>
          <a className="source" href={repository + "/blob/main/" + page.file}>
            View Markdown on GitHub ↗
          </a>
          <footer>
            {previous && (
              <a href={previous.url}>
                <small>← Previous</small>
                {previous.title}
              </a>
            )}
            {next && (
              <a className="next" href={next.url}>
                <small>Next →</small>
                {next.title}
              </a>
            )}
          </footer>
        </main>
        <aside>
          {!!toc?.length && (
            <>
              <strong>On this page</strong>
              {toc.map((item) => (
                <a key={item.url} href={item.url}>
                  {item.title}
                </a>
              ))}
            </>
          )}
        </aside>
      </div>
    </div>
  );
}
