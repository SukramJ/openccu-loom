// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

import { test, expect } from './helpers/fixtures';
import { mockAllApis } from './helpers/mock-api';

// #/reports lists the CCU diagnostic reports beside the Matter bridge's.
// No screenshot here: a new baseline is rendered in the CI container, not
// on a developer machine.

const PREFS = JSON.stringify({ theme: 'light', locale: 'en', navCollapsed: false, expertMode: false });

test.describe('Reports', () => {
  test.beforeEach(async ({ page }) => {
    await mockAllApis(page);
    await page.addInitScript((p) => localStorage.setItem('openccu-loom.prefs.v1', p), PREFS);
  });

  test('renders the page with its title and the empty CCU list', async ({ page }) => {
    await page.goto('http://localhost:5173/app/#/reports');
    await page.waitForSelector('#main');
    await expect(page.getByRole('heading', { name: 'Reports', level: 1 })).toBeVisible({ timeout: 10000 });
    await expect(page).toHaveTitle('Reports — OpenCCU-Loom');
    await expect(page.getByText('No CCU reports kept')).toBeVisible();
  });

  test('the navigation links the page', async ({ page }) => {
    await page.goto('http://localhost:5173/app/#/about');
    await page.waitForSelector('#main');
    await expect(page.getByRole('link', { name: 'Reports', exact: true }).first()).toHaveAttribute('href', '#/reports');
  });
});
