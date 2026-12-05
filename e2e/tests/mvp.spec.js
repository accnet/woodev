"use strict";

const { test, expect } = require("@playwright/test");
const fs = require("fs");
const path = require("path");
const { startIsolatedDaemon, httpGetRaw } = require("../helpers/daemon");

const SCREENSHOT_DIR = path.resolve(__dirname, "../../test-results");

test.describe("WooDev MVP End-to-End Flows (Real Daemon + Real Docker Stack)", () => {
  /** @type {Awaited<ReturnType<typeof startIsolatedDaemon>>} */
  let env;

  test.beforeAll(async () => {
    fs.mkdirSync(SCREENSHOT_DIR, { recursive: true });
    env = await startIsolatedDaemon();
  });

  test.afterAll(async () => {
    if (env) {
      await env.stop();
    }
  });

  test("Onboarding -> Services -> Create WP -> Overview/WP_DEBUG -> Disable/Enable -> Delete + Pre-delete Export -> Create Woo", async ({ page }) => {
    const consoleErrs = [];
    const serverErrs = [];
    page.on("console", (m) => {
      if (m.type() === "error") consoleErrs.push(m.text());
    });
    page.on("response", (r) => {
      if (r.status() >= 500) serverErrs.push(`${r.status()} ${r.url()}`);
    });

    // 1. First-run auth & redirect to /onboarding
    await page.goto(`${env.panelURL}/auth?token=${env.bootstrapToken}&next=/`, { waitUntil: "networkidle" });
    await expect(page).toHaveURL(/\/onboarding/);
    await expect(page.locator("h1")).toContainText("Welcome to WooDev");

    // Configure free test ports on onboarding form
    await page.fill('input[name="http_port"]', String(env.httpPort));
    await page.fill('input[name="https_port"]', String(env.httpsPort));
    await page.fill('input[name="mailpit_port"]', String(env.mailpitPort));

    await page.screenshot({ path: path.join(SCREENSHOT_DIR, "e2e-01-onboarding-light.png"), fullPage: true });
    await page.evaluate(() => window.woodevSetTheme("dark"));
    await page.waitForTimeout(80);
    await page.screenshot({ path: path.join(SCREENSHOT_DIR, "e2e-01-onboarding-dark.png"), fullPage: true });
    await page.evaluate(() => window.woodevSetTheme("light"));

    // Submit onboarding -> wait for real 5-container stack to initialize & start!
    await page.click("#onboarding-submit-btn");
    await page.waitForSelector('a[href="/sites"]', { timeout: 120_000 });
    await expect(page.locator("#onboarding-complete-cta")).toContainText("Continue to Websites", { timeout: 120_000 });
    await page.click('#onboarding-complete-cta a[href="/sites"]');
    await expect(page).toHaveURL(/\/sites$/);
    await expect(page.locator("body")).toContainText("No websites yet");

    // 2. Services page shows all 5 real containers running + Mailpit Open UI link
    await page.goto(`${env.panelURL}/services`, { waitUntil: "networkidle" });
    await expect(page.locator('[data-service-row="nginx"]')).toContainText("running", { timeout: 30_000 });
    await expect(page.locator('[data-service-row="mariadb"]')).toContainText("running", { timeout: 30_000 });
    await expect(page.locator('[data-service-row="php-8.3"]')).toContainText("running", { timeout: 30_000 });
    await expect(page.locator('[data-service-row="mailpit"]')).toContainText("running", { timeout: 30_000 });
    await expect(page.locator('[data-action-open-ui="mailpit"]')).toBeVisible();
    await page.screenshot({ path: path.join(SCREENSHOT_DIR, "e2e-02-services-light.png"), fullPage: true });

    // 3. Create real WordPress site via UI (/sites/new)
    await page.goto(`${env.panelURL}/sites/new`, { waitUntil: "networkidle" });
    await page.fill("#site-name", "E2E WP Blog");
    await page.waitForSelector('[data-domain-valid="true"]');
    await expect(page.locator("#site-slug")).toHaveValue("e2e-wp-blog");
    await page.check('input[name="kind"][value="wp"]');
    await page.click("#create-site-submit");

    // Wait for real WordPress site creation job to reach Website Ready summary!
    await page.waitForSelector("#site-created-summary", { timeout: 120_000 });
    await expect(page.locator("#site-created-summary")).toContainText("E2E WP Blog is live");
    await page.screenshot({ path: path.join(SCREENSHOT_DIR, "e2e-03-wp-created-light.png"), fullPage: true });

    // Verify real HTTP 200 response from the live WordPress site!
    const wpResp = await httpGetRaw(`http://127.0.0.1:${env.httpPort}/`, `e2e-wp-blog.localhost:${env.httpPort}`);
    expect(wpResp.status).toBe(200);
    expect(wpResp.body).toContain("E2E WP Blog");

    // 4. Site Details Overview: audit-logged Reveal, live WP_DEBUG toggle (real `wp config set`), Logs tab
    await page.click('a[href="/sites/e2e-wp-blog"]');
    await expect(page).toHaveURL(/\/sites\/e2e-wp-blog/);
    await expect(page.locator("h1")).toContainText("E2E WP Blog");

    await page.click('[data-reveal-secret="wp_admin_password"]');
    await page.waitForSelector('[data-revealed-secret="wp_admin_password"]');
    await page.check('#wp-debug-card input[name="wp_debug"]');
    await page.check('#wp-debug-card input[name="wp_debug_log"]');
    await page.selectOption("#wp-env-type", "development");
    await page.click("#save-wp-debug-btn");
    await expect(page.locator("#wp-debug-card")).toContainText("Updated wp-config.php", { timeout: 20_000 });

    await page.screenshot({ path: path.join(SCREENSHOT_DIR, "e2e-04-site-detail-light.png"), fullPage: true });
    await page.evaluate(() => window.woodevSetTheme("dark"));
    await page.waitForTimeout(80);
    await page.screenshot({ path: path.join(SCREENSHOT_DIR, "e2e-04-site-detail-dark.png"), fullPage: true });
    await page.evaluate(() => window.woodevSetTheme("light"));

    // Verify Logs tab shows real per-site log paths
    await page.click('[data-site-tab="logs"]');
    await expect(page.locator("#site-tab-panel")).toContainText("nginx-access.log");

    // 5. Websites List -> Disable -> verify real 503 Site Disabled -> Re-Enable -> verify real 200!
    await page.goto(`${env.panelURL}/sites`, { waitUntil: "networkidle" });
    await expect(page.locator('[data-site-row="e2e-wp-blog"]')).toContainText("Ready");
    await page.screenshot({ path: path.join(SCREENSHOT_DIR, "e2e-05-sites-list-light.png"), fullPage: false });
    await page.evaluate(() => window.woodevSetTheme("dark"));
    await page.waitForTimeout(80);
    await page.screenshot({ path: path.join(SCREENSHOT_DIR, "e2e-05-sites-list-dark.png"), fullPage: false });
    await page.evaluate(() => window.woodevSetTheme("light"));

    await page.click('[data-action-disable="e2e-wp-blog"]');
    await expect(page.locator('[data-site-row="e2e-wp-blog"]')).toContainText("Disabled", { timeout: 30_000 });
    const disabledResp = await httpGetRaw(`http://127.0.0.1:${env.httpPort}/`, `e2e-wp-blog.localhost:${env.httpPort}`);
    expect(disabledResp.status).toBe(503);
    expect(disabledResp.body).toContain("Site Disabled");

    await page.click('[data-action-enable="e2e-wp-blog"]');
    await expect(page.locator('[data-site-row="e2e-wp-blog"]')).toContainText("Ready", { timeout: 30_000 });
    const reenabledResp = await httpGetRaw(`http://127.0.0.1:${env.httpPort}/`, `e2e-wp-blog.localhost:${env.httpPort}`);
    expect(reenabledResp.status).toBe(200);
    expect(reenabledResp.body).toContain("E2E WP Blog");

    // 6. Delete WordPress site with ConfirmDestructive + pre-delete SQL export
    await page.click('[data-action-delete="e2e-wp-blog"]');
    await page.waitForSelector("#delete-site-e2e-wp-blog-input");
    await expect(page.locator("#delete-site-e2e-wp-blog-submit")).toBeDisabled();
    await page.fill("#delete-site-e2e-wp-blog-input", "e2e-wp-blog");
    await expect(page.locator("#delete-site-e2e-wp-blog-submit")).toBeEnabled();
    await page.click("#delete-site-e2e-wp-blog-submit");
    await expect(page.locator("body")).toContainText("No websites yet", { timeout: 45_000 });

    const preDelDir = path.join(env.workspaceDir, "backups", "pre-delete");
    const dumps = fs.readdirSync(preDelDir).filter((f) => f.startsWith("e2e-wp-blog-") && f.endsWith(".sql.gz"));
    expect(dumps.length).toBe(1);

    // 7. Create real WooCommerce site -> verify /shop/ returns HTTP 200!
    await page.goto(`${env.panelURL}/sites/new`, { waitUntil: "networkidle" });
    await page.fill("#site-name", "E2E Woo Shop");
    await page.waitForSelector('[data-domain-valid="true"]');
    await page.check('input[name="kind"][value="woo"]');
    await page.click("#create-site-submit");
    await page.waitForSelector("#site-created-summary", { timeout: 150_000 });
    await expect(page.locator("#site-created-summary")).toContainText("E2E Woo Shop is live");

    const shopResp = await httpGetRaw(`http://127.0.0.1:${env.httpPort}/shop/`, `e2e-woo-shop.localhost:${env.httpPort}`);
    expect(shopResp.status).toBe(200);
    expect(shopResp.body.toLowerCase()).toContain("woocommerce");

    expect(consoleErrs).toEqual([]);
    expect(serverErrs).toEqual([]);
  });
});
