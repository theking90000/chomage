import { test, expect } from "@playwright/test";

test("follow reconciliation to package management", async ({ page }) => {
  await page.goto("/");
  await page.getByRole("link", { name: "Read the docs" }).click();
  const article = page.locator("article");
  await article.getByRole("link", { name: "Reconciliation" }).click();
  await expect(page).toHaveURL(/\/docs\/distributions$/);
  await expect(article).toContainText("chomage-k8s");
  await expect(article).toContainText("chomage-operator");
  await article.getByRole("link", { name: "Flux" }).click();
  await expect(page).toHaveURL(
    /\/docs\/resources\/packages\.chomage\.dev\/package#flux$/,
  );
  await expect(page.locator("#flux")).toBeInViewport();
});

test("search a resource, check its schema and follow a reference", async ({
  page,
}) => {
  await page.goto("/docs");
  await expect(page.locator("html")).toHaveClass(/paused/);
  await page.keyboard.press("Control+k");
  await page.getByRole("searchbox").fill("TalosEnrollment");
  await page
    .getByRole("dialog")
    .getByRole("link", { name: /^TalosEnrollment/ })
    .click();
  await expect(page).toHaveURL(
    /\/docs\/resources\/talos\.chomage\.dev\/talos-enrollment$/,
  );
  const article = page.locator("article");
  await expect(
    article.getByRole("link", { name: "API definition" }),
  ).toHaveAttribute(
    "href",
    /\/blob\/main\/packages\/talosenrollment\/crds\/talosenrollments\.yaml$/,
  );
  await article.getByRole("link", { name: "NetworkMember" }).click();
  const sidebar = page.getByRole("navigation", { name: "Documentation" });
  await expect(
    sidebar.getByText("networking.chomage.dev", { exact: true }),
  ).toBeVisible();
  await expect(page).toHaveURL(
    /\/docs\/resources\/networking\.chomage\.dev\/network-member$/,
  );
  await expect(sidebar.locator('[aria-current="page"]')).toHaveText(
    "NetworkMember",
  );
});

test("browse the API on a phone without JavaScript", async ({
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
  await expect(
    nav.getByRole("link", { name: "Edge", exact: true }),
  ).toBeVisible();
  await expect(nav.getByRole("link", { name: "Edge CRD" })).toBeVisible();
  await nav.getByText("Resource API", { exact: true }).click();
  await nav.getByRole("link", { name: "KubernetesConfiguration" }).click();
  await expect(page.locator("article pre").first()).toContainText(
    "apiVersion: kubernetes.chomage.dev/v1",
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

test("find the Edge resource beside its installation guide", async ({
  page,
}) => {
  await page.goto("/docs/resources");
  const article = page.locator("article");
  await article.getByRole("link", { name: "Edge", exact: true }).click();
  await expect(page).toHaveURL(/\/docs\/applications\/edge\/edge$/);
  const edge = page
    .getByRole("navigation", { name: "Documentation" })
    .getByRole("group", { name: "Edge", exact: true });
  await expect(edge.locator('[aria-current="page"]')).toHaveText("Edge CRD");
  await edge.getByRole("link", { name: "Edge", exact: true }).click();
  await expect(page).toHaveURL(/\/docs\/applications\/edge$/);
  await expect(edge.locator('[aria-current="page"]')).toHaveText("Edge");
  await expect(edge.getByRole("link", { name: "Edge CRD" })).toBeVisible();
  await expect(
    article.getByRole("link", { name: "Edge", exact: true }),
  ).toHaveAttribute("href", "/docs/applications/edge/edge");
});

test("open DNS and find both CRDs in navigation and search", async ({
  page,
}) => {
  await page.goto("/docs/applications");
  const dns = page
    .getByRole("navigation", { name: "Documentation" })
    .getByRole("group", { name: "DNS", exact: true });
  await dns.getByRole("link", { name: "DNS", exact: true }).click();
  await expect(page).toHaveURL(/\/docs\/applications\/dns$/);
  for (const [kind, slug] of [
    ["Domain", "domain"],
    ["DNSBinding", "dns-binding"],
  ]) {
    const url = "/docs/applications/dns/" + slug;
    await expect(
      dns.getByRole("link", { name: kind + " CRD" }),
    ).toHaveAttribute("href", url);
    await expect(page.locator("html")).toHaveClass(/paused/);
    await page.getByRole("button", { name: /Search docs/ }).click();
    const dialog = page.getByRole("dialog");
    await dialog.getByRole("searchbox").fill(kind + " CRD");
    await expect(
      dialog.getByRole("link", { name: new RegExp("^" + kind + " CRD") }),
    ).toHaveAttribute("href", url);
    await dialog.getByRole("button", { name: "Close" }).click();
  }
});

test("open Certs and find the Certificate CRD", async ({ page }) => {
  await page.goto("/docs/applications");
  const certs = page
    .getByRole("navigation", { name: "Documentation" })
    .getByRole("group", { name: "Certs", exact: true });
  await certs.getByRole("link", { name: "Certs", exact: true }).click();
  await expect(page).toHaveURL(/\/docs\/applications\/certs$/);
  const url = "/docs/applications/certs/certificate";
  await expect(
    certs.getByRole("link", { name: "Certificate CRD" }),
  ).toHaveAttribute("href", url);
  await expect(page.locator("html")).toHaveClass(/paused/);
  await page.getByRole("button", { name: /Search docs/ }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("searchbox").fill("Certificate CRD");
  await expect(
    dialog.getByRole("link", { name: /^Certificate CRD/ }),
  ).toHaveAttribute("href", url, { timeout: 15000 });
});

test("open Ingress and find its CRDs and migration guides in navigation and search", async ({
  page,
}) => {
  await page.goto("/docs/applications");
  const ingress = page
    .getByRole("navigation", { name: "Documentation" })
    .getByRole("group", { name: "Ingress", exact: true });
  await ingress.getByRole("link", { name: "Ingress", exact: true }).click();
  await expect(page).toHaveURL(/\/docs\/applications\/ingress$/);
  for (const [title, slug] of [
    ["GatewayClass CRD migration", "gateway-class"],
    ["Gateway CRD migration", "gateway"],
    ["HTTPRoute CRD", "http-route"],
    ["ReferenceGrant CRD", "reference-grant"],
    ["TCPRoute CRD", "tcp-route"],
    ["TLSRoute CRD", "tls-route"],
    ["UDPRoute CRD", "udp-route"],
  ]) {
    const url = "/docs/applications/ingress/" + slug;
    await expect(
      ingress.getByRole("link", { name: title, exact: true }),
    ).toHaveAttribute("href", url);
    await expect(page.locator("html")).toHaveClass(/paused/);
    await page.getByRole("button", { name: /Search docs/ }).click();
    const dialog = page.getByRole("dialog");
    await dialog.getByRole("searchbox").fill(title);
    await expect(
      dialog.getByRole("link", { name: new RegExp("^" + title) }),
    ).toHaveAttribute("href", url);
    await dialog.getByRole("button", { name: "Close" }).click();
  }
});

test("expand a Package beside the CLI and find the application API", async ({
  page,
}) => {
  await page.goto("/docs/applications/git-watch");
  const article = page.locator("article");
  await expect(article).toContainText("chomage add git-watch");
  const declaration = article.locator("details");
  await expect(declaration.locator("pre")).toBeHidden();
  await declaration.locator("summary").click();
  await expect(declaration.locator("pre")).toContainText("chart: git-watch");
  await article.getByRole("link", { name: "GitWatch", exact: true }).click();
  await expect(page).toHaveURL(/git-watch\/git-watch$/);
  await expect(article).toContainText("ingress.domain");
});
