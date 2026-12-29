import { createSearchAPI } from "fumadocs-core/search/server";
import { pages, readPage } from "@/lib/docs";

export const dynamic = "force-static";
export const GET = createSearchAPI("simple", {
  indexes: () =>
    pages.map((page) => {
      const { headings, contents } = readPage(page).data.structuredData!;
      return {
        title: page.title,
        url: page.url,
        breadcrumbs: [page.domain ?? page.group],
        content: [...headings, ...contents]
          .map((item) => item.content)
          .join("\n"),
      };
    }),
}).staticGET;
