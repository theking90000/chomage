import type { MetadataRoute } from "next";
import { homepage } from "@/lib/links";

export const dynamic = "force-static";

export default function sitemap(): MetadataRoute.Sitemap {
  return [{ url: homepage }];
}
