// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

import { mount } from "svelte";
import App from "./App.svelte";
import { ownThePage } from "$lib/stores/page-reload";
import "./app.css";

const target = document.getElementById("app");
if (!target) {
  throw new Error("OpenCCU-Loom SPA: #app mount point missing from index.html");
}

ownThePage();
mount(App, { target });
