import { describe, expect, it } from "vitest";
import { formatGenDate, isSortableDate, lifespan, SEX_LABEL, SEX_OPTIONS, STATUS_OPTIONS, titleCase, vitalStatus, yearOf } from "./format";

describe("formatGenDate", () => {
  it("formats ISO and GEDCOM dates", () => {
    expect(formatGenDate("1850-03-12")).toBe("12 Mar 1850");
    expect(formatGenDate("1850-03")).toBe("Mar 1850");
    expect(formatGenDate("1850")).toBe("1850");
    expect(formatGenDate("ABT 1850")).toBe("c. 1850");
    expect(formatGenDate("BEF 12 MAR 1850")).toBe("before 12 Mar 1850");
    expect(formatGenDate("")).toBe("");
  });
});

describe("isSortableDate", () => {
  it("accepts the same formats as the server", () => {
    for (const ok of ["1850", "1850-03-12", "12 MAR 1850", "abt 1850", "BET 1850 AND 1860", "March 3, 1901", ""]) {
      expect(isSortableDate(ok), ok).toBe(true);
    }
    for (const bad of ["spring", "1850-13-01", "12/03/1850"]) expect(isSortableDate(bad), bad).toBe(false);
  });
});

describe("helpers", () => {
  it("computes lifespans and years", () => {
    expect(lifespan({ birthDate: "1900", deathDate: "1980" })).toBe("1900–1980");
    expect(lifespan({ birthDate: "1900", deathDate: "" })).toBe("b. 1900");
    expect(lifespan({ birthDate: "", deathDate: "", deceased: true })).toBe("Deceased");
    expect(yearOf("ABT 1850")).toBe(1850);
    expect(titleCase("family_milestone")).toBe("Family Milestone");
  });
});

describe("sex and status", () => {
  it("offers only Male, Female and Unknown", () => {
    expect(SEX_OPTIONS.map((o) => o.label)).toEqual(["Male", "Female", "Unknown"]);
    expect(SEX_OPTIONS.map((o) => o.value)).toEqual(["M", "F", "U"]);
    expect(Object.keys(SEX_LABEL).sort()).toEqual(["F", "M", "U"]);
  });
  it("derives Living or Deceased", () => {
    expect(STATUS_OPTIONS.map((o) => o.label)).toEqual(["Living", "Deceased"]);
    expect(vitalStatus({ deceased: false, deathDate: "" })).toBe("living");
    expect(vitalStatus({ deceased: true, deathDate: "" })).toBe("deceased");
    expect(vitalStatus({ deceased: false, deathDate: "1970-01-01" })).toBe("deceased");
    expect(vitalStatus({ deceased: false, deathDate: "", deathPlace: "Leeds" })).toBe("deceased");
  });
});

describe("names", () => {
  it("includes middle names when present", async () => {
    const { personName, shortName } = await import("./format");
    expect(personName({ givenName: "Mary", middleName: "Elizabeth Anne", surname: "Holloway" })).toBe("Mary Elizabeth Anne Holloway");
    expect(personName({ givenName: "Mary", middleName: "", surname: "Holloway" })).toBe("Mary Holloway");
    expect(personName({ givenName: "Mary", surname: "Holloway" })).toBe("Mary Holloway");
    expect(shortName({ givenName: "Mary", middleName: "elizabeth  Anne", surname: "Holloway" })).toBe("Mary E. A. Holloway");
    expect(shortName({ givenName: "Tom", middleName: "", surname: "Hale" })).toBe("Tom Hale");
    expect(shortName({ givenName: "", middleName: "", surname: "" })).toBe("Unnamed person");
  });
});

describe("linkedLabel", () => {
  it("summarizes linked people", async () => {
    const { linkedLabel } = await import("./format");
    const p = (id: number, name: string) => ({ id, uid: `u${id}`, name });
    expect(linkedLabel([])).toBe("Unlinked");
    expect(linkedLabel(undefined)).toBe("Unlinked");
    expect(linkedLabel([p(1, "Mary Hale")])).toBe("Linked to Mary Hale");
    expect(linkedLabel([p(1, "Mary Hale"), p(2, "Tom Hale")])).toBe("Linked to Mary Hale and Tom Hale");
    expect(linkedLabel([p(1, "A"), p(2, "B"), p(3, "C")])).toBe("Linked to 3 people");
  });
});
