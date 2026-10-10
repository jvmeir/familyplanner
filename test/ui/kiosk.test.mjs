// Synthetic browser tests for the server-rendered kiosk (templ + HTMX + SSE) and
// its live updates, using Playwright to drive a real Chrome/Edge against a
// running server (started by run.mjs). Covers:
//   - the kiosk page renders the shell + widgets,
//   - the footer "next" control swaps the view through the SSE loop,
//   - the health badge appears when an OAuth source needs reconnect.
import { test, before, after } from 'node:test';
import assert from 'node:assert/strict';
import { chromium } from 'playwright-core';

const BASE = process.env.FP_UI_BASE || 'http://localhost:8099';
const CHANNEL = process.env.FP_UI_CHANNEL || 'chrome';
const PASSPHRASE = process.env.FP_UI_PASSPHRASE || 'secret';

let browser, ctx, page;
const pageErrors = [];

before(async () => {
  browser = await chromium.launch({ channel: CHANNEL, headless: true });
  ctx = await browser.newContext({ viewport: { width: 1280, height: 720 } });
  page = await ctx.newPage();
  page.on('pageerror', (error) => pageErrors.push(error.message));
  // Pair the device (sets the fp_kiosk cookie).
  await page.goto(BASE + '/pair', { waitUntil: 'domcontentloaded' });
  await page.fill('input[name="passphrase"]', PASSPHRASE);
  await Promise.all([page.waitForNavigation(), page.click('button[type="submit"]')]);
});

after(async () => {
  await browser?.close();
  assert.deepEqual(pageErrors, [], 'no browser runtime errors');
});

test('kiosk renders the shell and widgets', async () => {
  await page.goto(BASE + '/kiosk', { waitUntil: 'load' });
  await page.waitForSelector('.view .widget', { timeout: 15000 });
  const s = await page.evaluate(() => ({
    widgets: document.querySelectorAll('.view .widget').length,
    title: document.querySelector('.w-title')?.textContent?.trim(),
    footer: !!document.querySelector('footer.kbar'),
    time: document.querySelector('.ktime')?.textContent?.trim() || '',
  }));
  assert.ok(s.widgets >= 1, 'renders at least one widget');
  assert.equal(s.title, 'Kerst', 'countdown widget name');
  assert.ok(s.footer, 'footer present');
  assert.match(s.time, /\d{1,2}:\d{2}/, 'live clock rendered');
  await page.waitForFunction((previous) => document.querySelector('#ktime')?.textContent?.trim() !== previous, s.time);
  await page.keyboard.press('i');
  await page.keyboard.press('o');
  await page.waitForSelector('#kscreens:not([hidden]) .kscreens-list li');
  assert.deepEqual((await page.locator('.kscreens-list li').allTextContents()).sort(), ['Aftellen', 'Demo'], 'screen picker lists seeded views');
  await page.keyboard.press('Escape');
});

test('next control swaps the view via the SSE loop', async () => {
  await page.goto(BASE + '/kiosk', { waitUntil: 'load' });
  await page.waitForSelector('#kview');
  // Wait for the SSE stream to set the initial footer view label.
  await page.waitForFunction(() => (document.querySelector('#kview')?.textContent || '').trim() !== '', null, { timeout: 10000 });
  const before = (await page.textContent('#kview'))?.trim();
  await page.click('.kfooter-controls button:nth-child(4)'); // ⏭ next -> fpCtl('next')
  await page.waitForFunction(
    (prev) => (document.querySelector('#kview')?.textContent || '').trim() !== prev,
    before,
    { timeout: 10000 },
  );
  const after = (await page.textContent('#kview'))?.trim();
  assert.notEqual(after, before, 'view label changed after next');
});

test('bulk countdown can be created, previews its grid, and removes expired events', async () => {
  await page.goto(BASE + '/login', { waitUntil: 'domcontentloaded' });
  await page.fill('input[name="passphrase"]', PASSPHRASE);
  await Promise.all([page.waitForNavigation(), page.click('button[type="submit"]')]);
  await page.goto(BASE + '/admin/widgets');
  await page.fill('input[name="name"]', 'Bulk test');
  await page.selectOption('select[name="type"]', 'bulk_countdown');
  await page.waitForSelector('textarea[name="events"]');
  await page.fill('textarea[name="events"]', '2099-12-25 | Christmas\n2000-01-01 | Expired\n2099-01-01 | New Year\n2099-06-01 | Summer');
  await page.fill('input[name="columns"]', '2');
  await page.fill('input[name="rows"]', '1');
  await page.click('form[hx-post="/admin/widgets"] button[type="submit"]');
  const row = page.locator('#widgetlist .row').filter({ hasText: 'Bulk test' });
  await row.waitFor();
  const edit = await row.locator('a').getAttribute('href');
  await page.goto(BASE + edit.replace('/edit', '/preview'));
  await page.waitForSelector('.bulk-countdown-event');
  assert.equal(await page.locator('.bulk-countdown-event').count(), 3);
  assert.deepEqual(await page.locator('.bulk-countdown-title').allTextContents(), ['New Year', 'Summer', 'Christmas']);
  const grid = await page.locator('.bulk-countdown').evaluate(el => {
    const cards = [...el.querySelectorAll('.bulk-countdown-event')].map(card => card.getBoundingClientRect());
    return { width: el.clientWidth, height: el.clientHeight, scrollHeight: el.scrollHeight, firstTop: cards[0].top, secondTop: cards[1].top, thirdTop: cards[2].top, cardHeight: cards[0].height };
  });
  assert.ok(grid.width > 0 && grid.height > 0);
  assert.equal(grid.firstTop, grid.secondTop, 'two columns');
  assert.ok(grid.thirdTop > grid.firstTop && grid.scrollHeight > grid.height, 'extra rows scroll');
  assert.ok(Math.abs(grid.cardHeight - grid.height) < 3, 'one visible row');
  await page.locator('.bulk-countdown-event').evaluateAll(els => els.forEach(el => el.dataset.expires = '1'));
  await page.waitForFunction(() => document.querySelectorAll('.bulk-countdown-event').length === 0);
  assert.ok(await page.locator('.bulk-countdown-empty').isVisible());
  await page.goto(BASE + edit);
  await page.selectOption('select[name="precision"]', 'dhms');
  await Promise.all([page.waitForNavigation(), page.locator('form').filter({ has: page.locator('select[name="precision"]') }).locator('button[type="submit"]').click()]);
  await page.goto(BASE + edit.replace('/edit', '/preview'));
  const live = page.locator('.bulk-countdown-days.countdown-live');
  assert.equal(await live.count(), 3);
  const previous = await live.first().textContent();
  assert.match(previous, /\d+d \d{2}u \d{2}m \d{2}s/);
  await page.waitForFunction(previous => document.querySelector('.bulk-countdown-days.countdown-live').textContent !== previous, previous);
});

// Runs last: creating an OAuth source makes the badge appear on the kiosk.
test('kiosk shows the health badge when an OAuth source needs reconnect', async () => {
  await page.goto(BASE + '/login', { waitUntil: 'domcontentloaded' });
  await page.fill('input[name="passphrase"]', PASSPHRASE);
  await Promise.all([page.waitForNavigation(), page.click('button[type="submit"]')]);

  await page.goto(BASE + '/admin/datasources', { waitUntil: 'load' });
  await page.fill('input[name="name"]', 'Outlook Test');
  await page.selectOption('select[name="type"]', 'ms_graph');
  await page.waitForTimeout(300);
  await page.click('form[hx-post="/admin/datasources"] button[type="submit"]');
  await page.waitForTimeout(500);

  await page.goto(BASE + '/kiosk', { waitUntil: 'load' });
  await page.waitForSelector('.khealth', { state: 'visible', timeout: 15000 });
  const badge = await page.evaluate(() => {
    const el = document.querySelector('.khealth');
    return { cls: el?.className || '', text: (el?.textContent || '').toLowerCase() };
  });
  assert.match(badge.cls, /khealth-error/, 'badge is error-level');
  assert.match(badge.text, /verbinden/, 'badge mentions reconnect');
});
