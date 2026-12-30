import { describe, expect, it } from "vitest";
import { compare, newer } from "./model";

describe("release notifications", () => {
  it("compares versions numerically, skipping missing and preview builds", () => {
    expect(newer("v26.12.22", "Xray 26.9.9")).toBe(true);
    expect(newer("3.5.18", "v3.5.18")).toBe(false);
    expect(newer("3.5.19-beta", "3.5.18")).toBe(false);
    expect(newer("3.5.18", "unknown")).toBe(false);
    expect(newer("v3.1.20261221", "3.1.20260814")).toBe(true);
  });
});
describe("config preview", () => {
  it("ignores key order and escapes JSON pointer paths", () => {
    expect(compare('{"a":1,"b":2}', '{"b":2, "a":1}')?.changes).toEqual([]);
    expect(compare('{"a/b~":[0,null]}', '{"a/b~":[0]}')?.changes).toEqual([
      { path: "/a~1b~0/1", before: "null", after: undefined },
    ]);
    expect(
      compare("{}", '{"__proto__":true}')?.changes[0]?.before,
    ).toBeUndefined();
  });
  it("bounds the preview and refuses malformed data", () => {
    expect(compare("[]", JSON.stringify(Array(500).fill(1)))?.truncated).toBe(
      true,
    );
    expect(compare("{}", "{")).toBeNull();
  });
});
