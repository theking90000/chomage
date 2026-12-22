import { pages } from "@/lib/docs";
import type { MetadataRoute } from "next";
import { homepage } from "@/lib/links";

export const dynamic = "force-static";

export default function sitemap(): MetadataRoute.Sitemap {
  return [
    { url: homepage },
    ...pages.map((page) => ({ url: new URL(page.url, homepage).href })),
  ];
}
