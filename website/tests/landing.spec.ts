import { test, expect } from "@playwright/test";
test("mobile navigation and server requirements", async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  await page.goto("/");
  await expect(page.locator("html")).toHaveClass(/paused/);
  const details = page.getByRole("button", { name: "What can I connect?" });
  await details.click();
  await expect(page.getByText(/Linux with kexec support/)).toBeVisible();
  await page.getByRole("link", { name: "Setup guide" }).focus();
  await page.keyboard.press("Escape");
  await expect(details).toBeFocused();
  await page.getByRole("button", { name: "Navigation" }).click();
  await page.getByRole("link", { name: "Principles", exact: true }).click();
  await expect(page).toHaveURL(/\/principles$/);
});
for (const route of ["/", "/principles", "/architecture", "/packages"]) {
  test("responsive static scenes " + route, async ({ page }) => {
    await page.goto(route);
    await expect(page.locator("h1")).toHaveCount(1);
    await expect(page.locator("nav [aria-current=page]")).toHaveAttribute(
      "href",
      route,
    );
    await expect(page.locator("html")).toHaveClass(/paused/);
    for (const width of [320, 360, 390, 768, 1440, 1920]) {
      await page.setViewportSize({ width, height: 900 });
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth),
      ).toBeLessThanOrEqual(width);
    }
    expect(
      await page
        .locator('a[href^="#"]')
        .evaluateAll(
          (links) =>
            links.filter(
              (a) => !document.getElementById(a.getAttribute("href")!.slice(1)),
            ).length,
        ),
    ).toBe(0);
    if (route === "/") return;
    await expect(page.locator("main button")).toHaveCount(0);
    const scene = page.locator(".storyScroll");
    await expect(scene).toHaveCSS("--progress", "1");
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await expect(page.locator("html")).toHaveClass(/motion-enabled/);
    await scene.evaluate((el) =>
      el.scrollIntoView({ block: "center", behavior: "instant" }),
    );
    await expect
      .poll(() =>
        scene.evaluate((el) =>
          parseFloat(getComputedStyle(el).getPropertyValue("--progress")),
        ),
      )
      .toBeLessThan(1);
    await page.getByRole("button", { name: "Pause motion" }).click();
    await expect(scene).toHaveCSS("--progress", "1");
  });
}
