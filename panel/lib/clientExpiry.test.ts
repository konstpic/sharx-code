import { describe, expect, it } from "vitest";
import { clientExpiryTimestamp } from "./format";

describe("client and bulk expiry payload", () => {
  it.each(["", "2027-02-29T12:00", "2028-02-30T12:00", "2028-02-29T", "2028-02-29T24:00"])(
    "rejects a missing or invalid local deadline %j", (value) => {
      expect(clientExpiryTimestamp(false, value)).toBeNull();
    },
  );
  it.each([[2027, 28], [2028, 29]])("preserves February in %i", (year, day) => {
    expect(clientExpiryTimestamp(false, `${year}-02-${day}T12:05`)).toBe(new Date(year, 1, day, 12, 5).getTime());
  });
  it("clears a deadline only in unlimited mode", () => {
    expect(clientExpiryTimestamp(true, "")).toBe(0);
    expect(clientExpiryTimestamp(true, "2028-02-29T12:00")).toBe(0);
  });
});
