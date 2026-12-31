// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

import { test, expect } from './helpers/fixtures';
import { mockAllApis, mockHiddenSurfaces, addStylesForStableScreenshots } from './helpers/mock-api';
import { DEVICE_URL, RECEIVER, SENDER, mockDeviceLinkEditor } from './helpers/link-device';

// The fleet-wide direct-links overview. Each row hands off to the link's
// own page, so the two things worth driving in a browser are that the
// hand-off exists and that it disappears when the profile removes the
// editor it points at.

const URL = 'http://localhost:5173/app/#/links';

test.describe('Direct links overview', () => {
  test.beforeEach(async ({ page }) => {
    await mockAllApis(page);
  });

  test('offers the hand-off to the link page', async ({ page }) => {
    await page.goto(URL);
    await page.waitForSelector('#main');
    await page.waitForTimeout(500);

    const edit = page.getByRole('link', { name: 'Edit', exact: true }).first();
    await expect(edit).toHaveAttribute('href', /#\/links\/[^/]+\/[^/]+$/);
  });

  // The state that shipped broken: with the link editor hidden the row
  // still offered an edit action and landed on a page that could not edit.
  test('drops the hand-off when the device link editor is hidden', async ({ page }) => {
    await mockHiddenSurfaces(page, ['device.configure.links']);

    await page.goto(URL);
    await page.waitForSelector('#main');
    await page.waitForTimeout(500);

    // The cross-device listing keeps its rows — the device detail has no
    // fleet-wide link view to fall back on.
    await expect(page.getByRole('link', { name: 'Edit', exact: true })).toHaveCount(0);
    await expect(page.getByText(/link editor is hidden in this profile/i)).toBeVisible();
  });
});

// ---------------------------------------------------------------------------
// The link page, reached from a device and driven end to end in a browser.
// ---------------------------------------------------------------------------

test.describe('Link page (Profileinstellung)', () => {
  test.beforeEach(async ({ page }) => {
    await mockAllApis(page);
  });

  // The device's link list hands off to the link's own page; the page
  // names both parties and writes the receiver side with one Apply. The
  // race of leaving the page while the PUT is in flight is pinned in the
  // vitest reproducer src/routes/LinkEditor.leave-mid-save.test.ts: after
  // a browser teardown has fully settled, Svelte answers a destroyed
  // derived from its cache, so the same gesture here could not reach it.
  test('opens a link from the device and writes its LINK paramset', async ({ page }) => {
    await mockDeviceLinkEditor(page, 0);

    await page.goto(DEVICE_URL);
    await page.waitForSelector('#main');

    await page.getByRole('link', { name: 'Edit', exact: true }).first().click();
    await expect(page).toHaveURL(
      new RegExp(`#/links/${encodeURIComponent(SENDER)}/${encodeURIComponent(RECEIVER)}$`),
    );

    await expect(page.getByRole('heading', { name: 'Stairwell light' })).toBeVisible();
    const header = page.getByTestId('link-peer-header');
    await expect(header.getByText('Test Switch · Push-button', { exact: true })).toBeVisible();
    await expect(header.getByText('Hall lamp · Switch', { exact: true })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Profile settings – sender' })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Profile settings – receiver' })).toBeVisible();

    const input = page
      .locator('[aria-labelledby="link-receiver-heading"] input[type="number"]')
      .first();
    await expect(input).toBeVisible();
    await input.fill('75');

    const putBody = page.waitForRequest(
      (r) => r.method() === 'PUT' && r.url().includes('/link-ps/'),
    );
    await page.getByRole('button', { name: 'Apply', exact: true }).click();
    // A LINK save is previewed before it leaves; its request line names the
    // per-peer endpoint the write actually uses.
    const dialog = page.getByRole('dialog', { name: 'Review this write' });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByText(`/link-ps/${SENDER}`)).toBeVisible();
    await dialog.getByRole('button', { name: 'Write', exact: true }).click();
    const request = await putBody;
    // The receiver side is written for the sender as its peer.
    expect(decodeURIComponent(request.url())).toContain(`${RECEIVER}/link-ps/${SENDER}`);
    await expect(page.getByText('Link saved.')).toBeVisible();
  });

  // Short and long belong side by side wherever a panel has the room, and
  // a larger window must never take the table away again: two panels next
  // to each other used to leave neither enough width for it.
  for (const { width, table, panels } of [
    { width: 700, table: false, panels: false },
    { width: 1280, table: true, panels: false },
    { width: 1600, table: true, panels: false },
    { width: 1920, table: true, panels: true },
  ]) {
    test(`lays out short and long at ${width}px`, async ({ page }) => {
      await page.setViewportSize({ width, height: 900 });
      await mockDeviceLinkEditor(page, 0);
      await page.goto(
        `http://localhost:5173/app/#/links/${encodeURIComponent(SENDER)}/${encodeURIComponent(RECEIVER)}`,
      );
      const receiver = page.locator('[aria-labelledby="link-receiver-heading"]');
      const sender = page.locator('[aria-labelledby="link-sender-heading"]');
      const short = receiver.locator('[data-keypress="short"] [data-row="ON_TIME"]');
      const long = receiver.locator('[data-keypress="long"] [data-row="ON_TIME"]');
      await expect(short).toBeVisible();
      await expect(long).toBeVisible();
      await expect(sender.locator('[data-keypress="short"]')).toBeVisible();

      const box = async (l: typeof short) => (await l.boundingBox())!;
      const [s, l] = [await box(short), await box(long)];
      if (table) {
        expect(l.y).toBe(s.y);
        expect(l.x).toBeGreaterThanOrEqual(s.x + s.width);
      } else {
        expect(l.y).toBeGreaterThanOrEqual(s.y + s.height);
      }
      const [from, to] = [await box(sender), await box(receiver)];
      if (panels) expect(to.x).toBeGreaterThanOrEqual(from.x + from.width);
      else expect(to.y).toBeGreaterThanOrEqual(from.y + from.height);
    });
  }
});

for (const theme of ['light', 'dark'] as const) {
  test.describe(`Link page visual - ${theme}`, () => {
    test.beforeEach(async ({ page }) => {
      await mockAllApis(page);
      await page.addInitScript((t) => {
        localStorage.setItem(
          'openccu-loom.prefs.v1',
          JSON.stringify({ theme: t, locale: 'en', navCollapsed: false, expertMode: false }),
        );
      }, theme);
    });

    test(`link page ${theme}`, async ({ page }) => {
      await mockDeviceLinkEditor(page, 0);
      await page.goto(
        `http://localhost:5173/app/#/links/${encodeURIComponent(SENDER)}/${encodeURIComponent(RECEIVER)}`,
      );
      await page.waitForSelector('#main');
      await expect(page.getByTestId('link-peer-header')).toBeVisible();
      await page.waitForTimeout(1500);
      await addStylesForStableScreenshots(page);
      await expect(page).toHaveScreenshot(`link-page-${theme}.png`, { fullPage: true });
    });
  });
}

for (const theme of ['light', 'dark'] as const) {
  test.describe(`Link wizard visual - ${theme}`, () => {
    test.beforeEach(async ({ page }) => {
      await mockAllApis(page);
      await page.addInitScript((t) => {
        localStorage.setItem(
          'openccu-loom.prefs.v1',
          JSON.stringify({ theme: t, locale: 'en', navCollapsed: false, expertMode: false }),
        );
      }, theme);
    });

    test(`link wizard step 1 ${theme}`, async ({ page }) => {
      await page.goto('http://localhost:5173/app/#/links/new');
      await page.waitForSelector('#main');
      await expect(page.getByText('First link partner')).toBeVisible();
      await page.waitForTimeout(1500);
      await addStylesForStableScreenshots(page);
      await expect(page).toHaveScreenshot(`link-wizard-${theme}.png`);
    });
  });
}
