// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

import { test, expect } from './helpers/fixtures';
import { mockAllApis } from './helpers/mock-api';

// The firmware files a CCU stores, on the Firmware page: list, changelog,
// upload and delete against a CCU mocked with two files.
test.describe('Device firmware files', () => {
  test.beforeEach(async ({ page }) => {
    await mockAllApis(page);
    await page.route('**/api/v1/system/ccu', (route) =>
      route.fulfill({
        json: {
          entries: [
            {
              name: 'ccu1',
              host: '192.0.2.29',
              available: true,
              model: 'CCU3',
              is_ha_app: false,
              configured_interfaces: ['HmIP-RF'],
              features: { 'device.firmware_files': { available: true } },
              readiness: { phase: 'ready', ready: true, interfaces_loaded: 1, interfaces_total: 1 },
            },
          ],
        },
      }),
    );
    let files = [
      { id: '289', name: 'HmIP-FSM', version: '1.22.8', min_system_version: '3.61.7' },
      { id: '321', name: 'HmIP-SWDO-I', version: '1.18.10', min_system_version: '3.65.11' },
    ];
    await page.route('**/api/v1/device-firmware/ccu1', (route) => {
      if (route.request().method() === 'GET') return route.fulfill({ json: { items: files } });
      return route.fulfill({
        status: 422,
        contentType: 'application/problem+json',
        json: { code: 'validation', title: 'rejected', status: 422, errors: [{ field: 'file', reason: 'needs_newer_system', min: '3.90.1' }] },
      });
    });
    await page.route('**/api/v1/device-firmware/ccu1/321/changelog', (route) =>
      route.fulfill({ json: { text: 'Version 1.18.10\nGeneral improvements' } }),
    );
    await page.route('**/api/v1/device-firmware/ccu1/321', (route) => {
      const file = files.find((f) => f.id === '321');
      files = files.filter((f) => f.id !== '321');
      return route.fulfill({ json: { file, refresh_failed: [] } });
    });
    await page.addInitScript(() => {
      localStorage.setItem(
        'openccu-loom.prefs.v1',
        JSON.stringify({ theme: 'light', locale: 'en', navCollapsed: false, expertMode: false }),
      );
    });
    await page.goto('http://localhost:5173/app/#/firmware');
  });

  test('lists, explains a rejected upload and deletes', async ({ page }) => {
    const section = page.getByRole('region', { name: 'Firmware files on the CCU' });
    await expect(section.getByText('HmIP-SWDO-I')).toBeVisible();
    await expect(section.getByText('3.65.11')).toBeVisible();

    const row = section.getByRole('row').filter({ hasText: 'HmIP-SWDO-I' });
    await row.getByRole('button', { name: 'Changelog' }).click();
    await expect(page.getByRole('dialog').getByText('General improvements')).toBeVisible();
    await page.getByRole('dialog').getByRole('button', { name: 'Close' }).last().click();

    await section.locator('input[type="file"]').setInputFiles({
      name: 'x.tgz',
      mimeType: 'application/gzip',
      buffer: Buffer.from('x'),
    });
    await expect(page.getByText('This firmware needs CCU firmware 3.90.1 or newer.')).toBeVisible();

    await row.getByRole('button', { name: 'Delete' }).click();
    await page.getByRole('alertdialog').or(page.getByRole('dialog')).getByRole('button', { name: 'Delete' }).click();
    await expect(page.getByText('HmIP-SWDO-I 1.18.10 deleted from ccu1.')).toBeVisible();
    await expect(section.getByText('HmIP-FSM')).toBeVisible();
    await expect(section.getByText('HmIP-SWDO-I')).toHaveCount(0);
  });
});
