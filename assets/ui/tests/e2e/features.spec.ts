// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

import { test, expect } from './helpers/fixtures';
import { mockAllApis, addStylesForStableScreenshots } from './helpers/mock-api';

// #/features sets the central's own feature state beside the catalog's
// support cells of every variant reachable through the daemon
// (fixtures/feature-catalog.json is the shipped catalog; the mocked
// central "ccu1" is a stock CCU, so the CCU column is its own).

function prefs(theme: 'light' | 'dark') {
  return JSON.stringify({ theme, locale: 'en', navCollapsed: false, expertMode: false });
}

test.describe('Features', () => {
  test.beforeEach(async ({ page }) => {
    await mockAllApis(page);
    await page.addInitScript((p) => localStorage.setItem('openccu-loom.prefs.v1', p), prefs('light'));
  });

  test('compares the variants and marks the own column', async ({ page }) => {
    await page.goto('http://localhost:5173/app/#/features');
    await page.waitForSelector('#main');
    await expect(page.getByRole('heading', { name: 'Features', level: 1 })).toBeVisible({ timeout: 10000 });
    await expect(page.getByRole('columnheader', { name: /CCU \(this system\)/ })).toBeVisible();
    await expect(page.getByRole('columnheader', { name: 'OpenCCU Lite' })).toBeVisible();
    // A variant only reachable directly is no column.
    await expect(page.getByRole('columnheader', { name: 'Homegear' })).toHaveCount(0);
    await expect(page.getByText('Creating backups', { exact: true })).toBeVisible();
  });

  test('the navigation links the page', async ({ page }) => {
    await page.goto('http://localhost:5173/app/#/about');
    await page.waitForSelector('#main');
    await expect(page.getByRole('link', { name: 'Features', exact: true }).first()).toHaveAttribute('href', '#/features');
  });
});

test.describe('Features - visual', () => {
  for (const theme of ['light', 'dark'] as const) {
    test(`features ${theme}`, async ({ page }) => {
      await mockAllApis(page);
      await page.addInitScript((p) => localStorage.setItem('openccu-loom.prefs.v1', p), prefs(theme));
      await page.goto('http://localhost:5173/app/#/features');
      await page.waitForSelector('#main');
      await expect(page.getByRole('heading', { name: 'Features', level: 1 })).toBeVisible({ timeout: 10000 });
      await page.waitForTimeout(500);
      await addStylesForStableScreenshots(page);
      await expect(page).toHaveScreenshot(`features-${theme}.png`);
    });
  }
});
