import { test, expect } from "@playwright/test";

test("search the static reference and follow Markdown links", async ({
  page,
}) => {
  await page.goto("/");
  await page.getByRole("link", { name: "Read the docs" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(
    "Chomage documentation",
  );
  await expect(page.locator("html")).toHaveClass(/paused/);
  await page.keyboard.press("Control+k");
  await page.getByRole("searchbox").fill("Machine");
  await page
    .getByRole("dialog")
    .getByRole("link", { name: /^Machine/ })
    .click();
  await expect(page).toHaveURL(/\/docs\/resources\/machine$/);
  await page.getByRole("link", { name: "resource naming rules" }).click();
  await expect(page.locator("#document-fields")).toBeInViewport();
  await expect(
    page.getByRole("link", { name: "machines", exact: true }),
  ).toHaveAttribute(
    "href",
    /\/blob\/main\/applications\/chomage\/crds\/machines.yaml$/,
  );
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
