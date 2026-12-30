// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

import { describe, it, expect } from "vitest";
import { csvField, toCsv } from "./csv";

describe("csvField", () => {
  it.each(["=", "+", "-", "@", "\t"])(
    "prefixes a cell starting with %j with an apostrophe",
    (lead) => {
      expect(csvField(`${lead}1`)).toBe(`'${lead}1`);
    },
  );

  it("neutralises and quotes a leading carriage return", () => {
    expect(csvField("\r=1")).toBe(`"'\r=1"`);
  });

  it("quotes a carriage return inside a cell", () => {
    expect(csvField("a\rb")).toBe('"a\rb"');
  });

  it("neutralises before quoting", () => {
    expect(csvField('=A("x")')).toBe(`"'=A(""x"")"`);
  });

  it("leaves ordinary text alone", () => {
    expect(csvField("Kitchen = main")).toBe("Kitchen = main");
    expect(csvField("")).toBe("");
  });
});

describe("toCsv", () => {
  it("encodes every cell and ends rows with CRLF", () => {
    expect(toCsv([["a", "=b"], ["c,d", "e"]])).toBe(`a,'=b\r\n"c,d",e`);
  });
});
