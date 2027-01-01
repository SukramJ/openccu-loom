// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

import { mount } from "svelte";
import App from "./App.svelte";
import { authStore } from "$lib/stores/auth.svelte";
import { fabricUI } from "$lib/stores/fabric-node.svelte";
import { ownThePage } from "$lib/stores/page-reload";
import "./app.css";

const target = document.getElementById("app");
if (!target) {
  throw new Error("OpenCCU-Loom SPA: #app mount point missing from index.html");
}

ownThePage();
// Ends the Matter pages' session with ours: pairing codes, fabrics and reports
// leave their stores, and the streams close.
authStore.onSignedOut(() => fabricUI.reset());
mount(App, { target });
