// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Puts the head of a source file on what openapi-typescript writes. The last
// step of `npm run gen:types`; the generator has no option for it.
import { readFileSync, writeFileSync } from "node:fs";

const file = new URL("../src/lib/api/types.generated.ts", import.meta.url);
const head = `// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from Home Assistant, Copyright The Home Assistant Authors, Apache-2.0.

`;

writeFileSync(file, head + readFileSync(file, "utf8"));
