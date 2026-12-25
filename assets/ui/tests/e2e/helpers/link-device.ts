// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

import type { Page } from '@playwright/test';

// A device with one direct link, for the link page in the SPA
// (links.spec.ts) and in the editor component (editor-component.spec.ts).

export const DEVICE = 'ABC123';
export const SENDER = 'ABC123:1';
export const RECEIVER = 'PEER999:2';
export const DEVICE_URL = `http://localhost:5173/app/#/devices/${DEVICE}?tab=links`;

// These routes live in their own helper rather than mock-api.ts on purpose: a
// device-links fixture in the shared helper would put rows on every other
// spec's links tab, which several baselines render as empty.
export async function mockDeviceLinkEditor(page: Page, putDelayMs: number) {
  // Routes the device detail needs before its links tab renders at all;
  // mirrors device-detail.spec.ts's applyDeviceMocks. The channels matter:
  // a device the detail view believes has none offers no Configure
  // sub-tabs, so the `?tab=links` deep link falls back to the channel
  // strip and the editor is never reachable.
  await page.route(`**/api/v1/devices/${DEVICE}`, (route) =>
    route.fulfill({
      json: {
        address: DEVICE,
        name: 'Test Switch',
        model: 'HmIP-PSM',
        interface: 'HmIP-RF',
        central: 'ccu',
        channels_count: 2,
        updatable: false,
        update_available: false,
        rooms: [],
        functions: [],
        master_pushes_config_pending: false,
        has_sub_devices: false,
        firmware: {},
        availability: { IsReachable: true, LowBattery: false, SignalStrength: -58 },
        channels: [
          {
            address: `${DEVICE}:0`,
            number: 0,
            name: '',
            type: 'MAINTENANCE',
            type_label: 'Maintenance',
            paramset_key: 'VALUES',
            paramset_keys: ['VALUES', 'MASTER'],
            data_points_count: 6,
          },
          {
            address: SENDER,
            number: 1,
            name: 'Push-button',
            type: 'KEY_TRANSCEIVER',
            type_label: 'Push-button',
            paramset_key: 'VALUES',
            paramset_keys: ['VALUES', 'MASTER', 'LINK'],
            data_points_count: 3,
          },
        ],
      },
    }),
  );
  await page.route('**/api/v1/devices/*/central-links*', (route) =>
    route.fulfill({ json: [] }),
  );
  await page.route('**/api/v1/devices/*/schedule', (route) =>
    route.fulfill({ status: 404, body: JSON.stringify({ detail: 'no schedule' }) }),
  );
  await page.route('**/api/v1/**/channels/*/data-points', (route) =>
    route.fulfill({ json: [] }),
  );
  await page.route('**/api/v1/sessions/edit', (route) =>
    route.fulfill({
      json: {
        token: 'e2e-link-token',
        key: `channel:${SENDER}:LINK`,
        subject: 'admin',
        expires: new Date(Date.now() + 300000).toISOString(),
      },
    }),
  );
  await page.route('**/api/v1/sessions/edit/heartbeat', (route) =>
    route.fulfill({ status: 204, body: '' }),
  );
  await page.route('**/api/v1/devices/*/links*', (route) =>
    route.fulfill({
      json: [
        {
          sender_address: SENDER,
          receiver_address: RECEIVER,
          name: 'Stairwell light',
          description: '',
          direction: 'outgoing',
          sender_channel_type: 'KEY_TRANSCEIVER',
          sender_channel_type_label: 'Push-button',
          sender_device_name: 'Test Switch',
          receiver_channel_type: 'SWITCH_VIRTUAL_RECEIVER',
          receiver_channel_type_label: 'Switch',
          receiver_device_name: 'Hall lamp',
        },
      ],
    }),
  );
  // Parsed with a regex, not `new URL`: this file's own `URL` constant
  // (the overview route above) shadows the global constructor.
  await page.route('**/api/v1/**/channels/*/ui-schema*', (route) => {
    const m = route
      .request()
      .url()
      .match(/devices\/([^/]+)\/channels\/(\d+)\/ui-schema/);
    const address = decodeURIComponent(m?.[1] ?? '');
    const channel = Number(m?.[2] ?? 0);
    return route.fulfill({
      json: {
        channel: {
          address: `${address}:${channel}`,
          number: channel,
          type: 'SWITCH_VIRTUAL_RECEIVER',
          device_address: address,
        },
        parameters: [
          {
            name: 'SHORT_ON_TIME',
            label: 'Short on time',
            type: 'FLOAT',
            operations: { read: true, write: true, event: true },
            flags: { visible: true, internal: false, service: false },
            observed: true,
            value: 50,
          },
          {
            name: 'LONG_ON_TIME',
            label: 'Long on time',
            type: 'FLOAT',
            operations: { read: true, write: true, event: true },
            flags: { visible: true, internal: false, service: false },
            observed: true,
            value: 50,
          },
        ],
        // The receiver side carries easymode profiles, shaped like the
        // archive's: profile 0 is Expert, the stored values match profile 3.
        ...(address === RECEIVER.split(':')[0]
          ? {
              profile: {
                receiver_type: 'SWITCH_VIRTUAL_RECEIVER',
                sender_type: 'KEY_TRANSCEIVER',
                active_profile_id: 3,
                raw: {
                  KEY_TRANSCEIVER: {
                    profiles: [
                      { id: 0, name: { en: 'Expert' }, params: {} },
                      { id: 1, name: { en: 'Switch on' }, params: {} },
                      {
                        id: 3,
                        name: { en: 'Switch on / off' },
                        description: {
                          en: 'A short or long press toggles the switch for the set time.',
                        },
                        params: {
                          SHORT_ON_TIME: { constraint_type: 'range', min_value: 0, max_value: 100 },
                          LONG_ON_TIME: { constraint_type: 'range', min_value: 0, max_value: 100 },
                        },
                      },
                    ],
                  },
                },
              },
            }
          : {}),
      },
    });
  });
  await page.route('**/api/v1/devices/*/link-ps/**', async (route) => {
    await new Promise((resolve) => setTimeout(resolve, putDelayMs));
    await route.fulfill({ status: 204, body: '' });
  });
}
