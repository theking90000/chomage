import { test, expect } from "@playwright/test";

test("search the static reference and follow Markdown links", async ({
  page,
}) => {
  await page.goto("/");
  await page.getByRole("link", { name: "Read the docs" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Chomage");
  await expect(page.locator("html")).toHaveClass(/paused/);
  await page.keyboard.press("Control+k");
  await page.getByRole("searchbox").fill("Machine");
  await page
    .getByRole("dialog")
    .getByRole("link", { name: /^Machine/ })
    .click();
  await expect(page).toHaveURL(/\/docs\/resources\/core\/machine$/);
  const sidebar = page.getByRole("navigation", { name: "Documentation" });
  const active = sidebar.locator('[aria-current="page"]');
  await expect(active).toBeVisible();
  await sidebar.getByText("Resources", { exact: true }).click();
  await expect(active).toBeHidden();
  await expect(
    page.locator("article").getByRole("link", { name: "Spec", exact: true }),
  ).toHaveAttribute(
    "href",
    /\/blob\/300a158e2b1867d0486b99550f97833b9a6e7cd7\/applications\/core\/crds\/machines\.yaml$/,
  );
  await page
    .getByRole("link", { name: "network membership", exact: true })
    .click();
  await expect(page).toHaveURL(
    /\/docs\/resources\/networking\/network-member#example$/,
  );
  await expect(page.locator("#example")).toBeInViewport();
});

test("mobile reference works without JavaScript", async ({
  browser,
  baseURL,
}) => {
  const page = await browser.newPage({
    baseURL,
    javaScriptEnabled: false,
    viewport: { width: 375, height: 812 },
  });
  await page.goto("/docs");
  await page.getByText("Browse docs").click();
  const nav = page.getByRole("navigation");
  await expect(nav.getByText("Application", { exact: true })).toBeHidden();
  await nav.getByText("Resources", { exact: true }).click();
  await page
    .getByRole("navigation")
    .getByRole("link", { name: "Application", exact: true })
    .click();
  await expect(page.locator("article pre").first()).toContainText(
    "apiVersion: chomage.dev/v1",
  );
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(375);
  await expect(page.locator("td").first()).toHaveAttribute(
    "data-label",
    "Field",
  );
  await page.close();
});

test("follow Application guides and resource pages at their public routes", async ({
  page,
}) => {
  await page.goto("/docs/applications");
  const article = page.locator("article");
  const sidebar = page.getByRole("navigation", { name: "Documentation" });
  await expect(
    sidebar.getByRole("link", { name: "Networking", exact: true }),
  ).toBeVisible();
  await article.getByRole("link", { name: "Networking", exact: true }).click();
  await expect(page).toHaveURL(/\/docs\/applications\/networking$/);
  await expect(
    article.getByRole("link", { name: "Network", exact: true }),
  ).toHaveAttribute("href", "/docs/resources/networking/network");
  await article
    .getByRole("link", { name: "NetworkMember", exact: true })
    .click();
  await expect(page).toHaveURL(
    /\/docs\/resources\/networking\/network-member$/,
  );
  await expect(
    sidebar.locator("strong", { hasText: /^networking$/ }),
  ).toBeVisible();
  await expect(
    article.getByRole("link", { name: "Spec", exact: true }),
  ).toHaveAttribute(
    "href",
    /\/blob\/300a158e2b1867d0486b99550f97833b9a6e7cd7\/applications\/networking\/crds\/networkmembers\.yaml$/,
  );
  await page.goto("/docs/resources");
  await expect(
    article.getByRole("link", { name: "NetworkMember" }),
  ).toHaveAttribute("href", "/docs/resources/networking/network-member");
  await page.keyboard.press("Control+k");
  await page.getByRole("searchbox").fill("NetworkMember");
  await expect(
    page.getByRole("dialog").getByRole("link", { name: /^NetworkMember/ }),
  ).toHaveAttribute("href", "/docs/resources/networking/network-member");
});
