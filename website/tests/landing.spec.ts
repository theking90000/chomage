import { test, expect } from "@playwright/test";

test.beforeEach(async ({ page }) => {
  await page.goto("/");
  // The static document is readable before React attaches the controls.
  await expect(page.locator("html")).toHaveClass(/paused/);
});

test("mobile navigation, anchor targets and server details", async ({
  page,
}) => {
  await page.setViewportSize({ width: 375, height: 812 });
  const menu = page.getByRole("button", { name: "Navigation" });
  await menu.click();
  await page.getByRole("link", { name: "Cluster", exact: true }).click();
  await expect(page).toHaveURL(/#cluster$/);
  await expect(menu).toHaveAttribute("aria-expanded", "false");
  const details = page.getByRole("button", { name: "What can I connect?" });
  await details.click();
  const guide = page.getByRole("link", { name: "Setup guide" });
  await guide.focus();
  await page.keyboard.press("Escape");
  await expect(details).toBeFocused();
  await expect(details).toHaveAttribute("aria-expanded", "false");
  const missing = await page
    .locator('a[href^="#"]')
    .evaluateAll((links) =>
      links
        .map((a) => a.getAttribute("href")!)
        .filter((hash) => !document.getElementById(hash.slice(1))),
    );
  expect(missing).toEqual([]);
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(375);
});

test("the selected application controls both the details and the example file", async ({
  page,
}) => {
  await page.getByRole("button", { name: "Journal" }).click();
  await expect(
    page.getByRole("heading", { name: "Ask me first" }),
  ).toBeVisible();
  const viewFile = page.getByRole("button", { name: "View Git file" });
  await viewFile.click();
  const dialog = page.getByRole("dialog", { name: "journal.yaml" });
  await expect(dialog.locator("code")).toContainText("name: charts/journal");
  await page.keyboard.press("Escape");
  await expect(viewFile).toBeFocused();
  await page.getByRole("button", { name: "Public" }).click();
  await expect(page.locator("#apps").getByRole("status")).toContainText(
    "Public",
  );
});

test("reduced motion keeps diagrams readable and update steps selectable", async ({
  page,
}) => {
  const demo = page.locator("#fabric");
  await demo.scrollIntoViewIfNeeded();
  await expect(demo).toHaveAttribute("data-active", "false");
  await expect(page.locator("#map")).toContainText("Connected");
  await page.getByRole("button", { name: /Editor Saves your choice/ }).click();
  await expect(page.locator("#handoff")).toContainText(
    "private Git repository",
  );
  await page.getByRole("button", { name: "Resume motion" }).click();
  await demo.scrollIntoViewIfNeeded();
  await expect(demo).toHaveAttribute("data-active", "true");
  await expect
    .poll(() =>
      demo
        .locator(".ports")
        .evaluate((svg) => svg.getAnimations({ subtree: true }).length),
    )
    .toBeGreaterThan(0);
  await page.getByRole("button", { name: "Pause motion" }).click();
  await expect(page.locator("html")).toHaveClass(/paused/);
});
