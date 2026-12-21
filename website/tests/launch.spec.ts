import { test, expect } from "@playwright/test";

const home = "https://chomage.dev/";

test("search and sharing URLs work without JavaScript", async ({
  browser,
  baseURL,
  request,
}) => {
  const page = await browser.newPage({
    baseURL,
    javaScriptEnabled: false,
    userAgent: "Twitterbot/1.0",
  });
  await page.goto("/");
  await expect(page.locator('link[rel="canonical"]')).toHaveJSProperty(
    "href",
    home,
  );
  await expect(page.locator("meta[name=robots][content*=noindex]")).toHaveCount(
    0,
  );

  const image = await page
    .locator('meta[property="og:image"]')
    .getAttribute("content");
  expect(image).toMatch(/^https:\/\/chomage\.dev\//);
  await expect(page.locator('meta[name="twitter:image"]')).toHaveAttribute(
    "content",
    image!,
  );
  const card = await request.get(new URL(image!).pathname);
  expect(card.ok()).toBeTruthy();
  expect(card.headers()["content-type"]).toContain("image/png");
  const software = JSON.parse(
    await page.locator('script[type="application/ld+json"]').innerText(),
  );
  expect(software).toMatchObject({
    "@type": "SoftwareApplication",
    url: home,
    image,
  });
  await page.close();

  const robots = await request.get("/robots.txt");
  expect(await robots.text()).toContain(`Sitemap: ${home}sitemap.xml`);
  const sitemap = await request.get("/sitemap.xml");
  expect(await sitemap.text()).toContain(`<loc>${home}</loc>`);
});

test("keyboard users can skip navigation", async ({ page }) => {
  await page.goto("/");
  await page.keyboard.press("Tab");
  await expect(
    page.getByRole("link", { name: "Skip to content" }),
  ).toBeFocused();
  await page.keyboard.press("Enter");
  await page.keyboard.press("Tab");
  await expect(
    page.getByRole("link", { name: "See how it works" }),
  ).toBeFocused();
});
