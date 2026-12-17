import { describe, expect, it } from "vitest";
import { missingAddress, money, SIZES, sizeLabel, WHCC_ITEM_STATUS } from "./model";

describe("whcc model", () => {
  it("offers exactly the six album sizes", () => {
    expect(SIZES.map((s) => s.label)).toEqual(["10x10", "11x14 H", "11x14 V", "12x12", "9x12 H", "9x12 V"]);
    expect(sizeLabel("9x12_v")).toBe("9x12 V");
  });
  it("labels WHCC item statuses, treating failed as not finished", () => {
    expect(WHCC_ITEM_STATUS.failed.label).toBe("Not finished yet");
    expect(WHCC_ITEM_STATUS.ready.tone).toBe("brand");
  });
  it("formats WHCC prices in either shape", () => {
    expect(money({ value: "76.45", code: "USD" })).toBe("$76.45");
    expect(money({ value: 98, currency: "USD" })).toBe("$98.00");
    expect(money(undefined)).toBe("—");
  });
  it("lists missing address fields", () => {
    expect(missingAddress({ name: "A", addr1: "", city: "Eagan", state: "", zip: "55121", country: "US" })).toEqual(["street", "state"]);
  });
});
