// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

import type { Page } from '@playwright/test';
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

// ---------------------------------------------------------------------------
// The expert view of a wall switch whose own button is the sender: the sender
// has no link parameters, the receiver has 22 for each keypress.
// ---------------------------------------------------------------------------

async function mockExpertLink(page: Page) {
  await mockDeviceLinkEditor(page, 0);
  const base = {
    operations: { read: true, write: true, event: false },
    flags: { visible: true, internal: false, service: false },
    observed: true,
  };
  const number = (name: string, label: string, value: number, max: number) => ({
    ...base, name, label, type: 'INTEGER', min: 0, max, value, default: value,
  });
  const list = (name: string, label: string, keys: [string, string][], value: number) => ({
    ...base, name, label, type: 'ENUM', value, default: keys[value][0],
    value_list: keys.map(([key, text], i) => ({ value: i, key, label: text })),
  });
  const conditions: [string, string][] = [
    ['VALUE_GE_LO', '≥ lower threshold'], ['VALUE_GE_HI', '≥ upper threshold'],
    ['VALUE_LT_LO', '< lower threshold'], ['VALUE_LT_HI', '< upper threshold'],
    ['VALUE_BETWEEN', 'between the thresholds'], ['VALUE_OUTSIDE', 'outside the thresholds'],
  ];
  const targets: [string, string][] = [
    ['NO_JUMP_IGNORE_COMMAND', 'No jump'], ['ON_DELAY', 'Switch-on delay'], ['ON', 'On'],
    ['OFF_DELAY', 'Switch-off delay'], ['OFF', 'Off'],
  ];
  const states: [string, string][] = [
    ['OFF', 'Off'], ['OFFDELAY', 'Switch-off delay'], ['ON', 'On'], ['ONDELAY', 'Switch-on delay'],
  ];
  const side = (prefix: string, word: string) => [
    number(`${prefix}_COND_VALUE_HI`, `Upper threshold (${word})`, 150, 255),
    number(`${prefix}_COND_VALUE_LO`, `Lower threshold (${word})`, 50, 255),
    ...states.map(([k, l]) => list(`${prefix}_CT_${k}`, `Condition ${l} (${word})`, conditions, 0)),
    ...states.map(([k, l], i) => list(`${prefix}_JT_${k}`, `Jump target ${l} (${word})`, targets, i + 1)),
    { ...base, name: `${prefix}_MULTIEXECUTE`, label: `Multiple execution (${word})`, type: 'BOOL', value: false, default: false },
    ...states.flatMap(([k, l]) => [
      number(`${prefix}_${k}_TIME_BASE`, `${l} time (${word})`, 0, 7),
      number(`${prefix}_${k}_TIME_FACTOR`, `${l} time (${word})`, 0, 31),
    ]),
    ...states.filter(([k]) => !k.endsWith('DELAY')).map(([k, l]) =>
      list(`${prefix}_${k}_TIME_MODE`, `${l} time mode (${word})`, [['TIME_IS_ABSOLUTE', 'Absolute'], ['TIME_IS_MINIMAL', 'Minimal']], 0)),
    list(`${prefix}_PROFILE_ACTION_TYPE`, `Profile action type (${word})`,
      [['INACTIVE', 'Inactive'], ['PROFILE_ACTION_TYPE_JUMP', 'Jump'], ['TOGGLE', 'Toggle']], 1),
  ];
  await page.route('**/api/v1/**/channels/*/ui-schema*', (route) => {
    const receiver = route.request().url().includes(RECEIVER.split(':')[0] + '/channels');
    return route.fulfill({
      json: {
        channel: { address: receiver ? RECEIVER : SENDER, number: 1, type: 'X', device_address: 'X' },
        parameters: receiver ? [...side('SHORT', 'short'), ...side('LONG', 'long')] : [],
      },
    });
  });
}

const EXPERT_LINK = `http://localhost:5173/app/#/links/${encodeURIComponent(SENDER)}/${encodeURIComponent(RECEIVER)}`;

test.describe('Link page in the expert view', () => {
  test.beforeEach(async ({ page }) => {
    await mockAllApis(page);
    await mockExpertLink(page);
  });

  test('a sender without parameters leaves the width to the receiver', async ({ page }) => {
    await page.setViewportSize({ width: 1920, height: 900 });
    await page.goto(EXPERT_LINK);
    await expect(page.getByText('This sender has no link parameters to set.')).toBeVisible();
    const panels = await page.getByTestId('link-panels').boundingBox();
    const receiver = await page.locator('[aria-labelledby="link-receiver-heading"]').boundingBox();
    expect(receiver!.width).toBe(panels!.width);
  });

  for (const width of [700, 1280, 1666, 1920]) {
    test(`label and widget share a line at ${width}px`, async ({ page }) => {
      await page.setViewportSize({ width, height: 900 });
      await page.goto(EXPERT_LINK);
      const short = page.locator('[data-keypress="short"]');
      for (const stem of ['CT_OFFDELAY', 'OFFDELAY_TIME']) {
        const row = short.locator(`[data-row="${stem}"]`);
        const widget = (await row.locator('[aria-haspopup="listbox"]').boundingBox({ timeout: 5000 }))!;
        const label = (await row.getByText(/Switch-off delay/).first().boundingBox())!;
        expect(widget.x).toBeGreaterThanOrEqual(label.x + label.width);
        expect(label.y).toBeLessThan(widget.y + widget.height);
      }
      // The widgets of one block start on one line.
      const lefts = await short.locator('[aria-haspopup="listbox"]').evaluateAll((els) =>
        els.map((e) => Math.round(e.getBoundingClientRect().left)));
      expect(new Set(lefts).size).toBe(1);
    });
  }
});

for (const theme of ['light', 'dark'] as const) {
  test(`link page expert view ${theme}`, async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await mockAllApis(page);
    await page.addInitScript((t) => {
      localStorage.setItem(
        'openccu-loom.prefs.v1',
        JSON.stringify({ theme: t, locale: 'en', navCollapsed: false, expertMode: false }),
      );
    }, theme);
    await mockExpertLink(page);
    await page.goto(EXPERT_LINK);
    const table = page.getByTestId('keypress-table');
    await expect(table).toBeVisible();
    await addStylesForStableScreenshots(page);
    await expect(table).toHaveScreenshot(`link-expert-${theme}.png`);
  });
}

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
