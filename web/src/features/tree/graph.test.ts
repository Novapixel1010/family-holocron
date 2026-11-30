import { describe, expect, it } from "vitest";
import type { GraphLink, GraphPerson, GraphRole } from "@/api/types";
import { buildFlow, dagreSpacing, DEFAULT_TREE_LAYOUT, legendItems, lineAppearance, familyUnits, mergeGraph, overlaps, personKey, visibleGraph, PERSON_H, PERSON_W, UNION_SIZE, type TreeGraph } from "./graph";

const person = (id: number, generation: number, role: GraphRole = "ancestor", hasMore = false): GraphPerson => ({
  id, name: `P${id}`, givenName: `P${id}`, middleName: "", surname: "", sex: "U", birthDate: "", deathDate: "", birthYear: 0, deathYear: 0,
  living: true, portraitMediaId: null, hasAbout: false, generation, role, hasMore,
});
let relId = 100;
const parent = (p: number, c: number, subtype = "biological"): GraphLink => ({ id: relId++, type: "parent", source: p, target: c, subtype });
const spouse = (a: number, b: number, subtype = "married"): GraphLink => ({ id: relId++, type: "spouse", source: a, target: b, subtype });

// Kid(1) ← Dad(2) & Mom(3); Dad ← AuntA(4); Mom ← UncleB(5); AuntA & UncleB ← GP1(6) & GP2(7).
// Dad and Mom are cousins, so GP1/GP2 are reached twice (pedigree collapse).
const pedigree: TreeGraph = {
  people: [person(1, 0, "root"), person(2, 1), person(3, 1), person(4, 2), person(5, 2), person(6, 3), person(7, 3, "ancestor", true)],
  links: [parent(2, 1), parent(3, 1), parent(4, 2), parent(5, 3), parent(6, 4), parent(7, 4), parent(6, 5), parent(7, 5), spouse(2, 3), spouse(6, 7)],
};

const personIds = (nodes: { id: string; type?: string }[]) => nodes.filter((n) => n.type === "person").map((n) => n.id).sort();

describe("ancestor flow", () => {
  const vis = visibleGraph(pedigree, 1, "ancestors", new Set());
  const flow = buildFlow(vis, 1, "ancestors");

  it("renders every person exactly once with unique node and edge ids", () => {
    expect(personIds(flow.nodes)).toEqual([1, 2, 3, 4, 5, 6, 7].map(personKey).sort());
    expect(new Set(flow.nodes.map((n) => n.id)).size).toBe(flow.nodes.length);
    expect(new Set(flow.edges.map((e) => e.id)).size).toBe(flow.edges.length);
  });

  it("represents every relationship as an edge", () => {
    const covered = new Set(flow.edges.flatMap((e) => e.data!.relationshipIds));
    for (const l of pedigree.links) expect(covered.has(l.id), `relationship ${l.id}`).toBe(true);
    // Every edge connects existing nodes.
    const ids = new Set(flow.nodes.map((n) => n.id));
    for (const e of flow.edges) expect(ids.has(e.source) && ids.has(e.target)).toBe(true);
  });

  it("shares one couple junction for GP1+GP2 feeding both of their children", () => {
    const { units } = familyUnits(vis);
    const gp = units.find((u) => u.key === "u-6-7")!;
    expect(gp.spouse).toBeDefined();
    expect(gp.children.map((c) => c.id).sort()).toEqual([4, 5]);
  });

  it("lays out without overlapping cards, root at the bottom and ancestors above", () => {
    expect(overlaps(flow.nodes)).toEqual([]);
    const y = (id: number) => flow.nodes.find((n) => n.id === personKey(id))!.position.y;
    expect(y(2)).toBeLessThan(y(1) - PERSON_H);
    expect(y(4)).toBeLessThan(y(2) - PERSON_H);
    expect(y(6)).toBeLessThan(y(4) - PERSON_H);
    expect(y(2)).toBe(y(3)); // co-parents share a row
  });

  it("flags expandability from lineage links and server hasMore", () => {
    const data = (id: number) => flow.nodes.find((n) => n.id === personKey(id))!.data as { outward: number; person: GraphPerson };
    expect(data(1).outward).toBe(2);
    expect(data(6).outward).toBe(0);
    expect(data(7).person.hasMore).toBe(true);
  });
});

describe("collapse", () => {
  it("hides a subtree but keeps ancestors still reachable through another path", () => {
    const dadCollapsed = visibleGraph(pedigree, 1, "ancestors", new Set([2]));
    expect(dadCollapsed.people.map((p) => p.id).sort()).toEqual([1, 2, 3, 5, 6, 7]); // AuntA hidden, GP1/GP2 via Mom
    const both = visibleGraph(pedigree, 1, "ancestors", new Set([2, 3]));
    expect(both.people.map((p) => p.id).sort()).toEqual([1, 2, 3]);
    expect(both.links.every((l) => [1, 2, 3].includes(l.source) && [1, 2, 3].includes(l.target))).toBe(true);
  });
});

describe("descendant flow with partners", () => {
  // Root Dad(2) + Mom(3, partner) → Kid(1); Kid + Partner(8, no spouse record) → Grandkid(9); Kid & Spouse2(10) childless.
  const g: TreeGraph = {
    people: [person(2, 0, "root"), person(3, 0, "partner"), person(1, 1, "descendant"), person(8, 1, "partner"), person(10, 1, "partner"), person(9, 2, "descendant")],
    links: [parent(2, 1), parent(3, 1), parent(1, 9), parent(8, 9), spouse(2, 3), spouse(1, 10)],
  };
  it("includes every partner and places partners beside the person they are linked to", () => {
    const flow = buildFlow(visibleGraph(g, 2, "descendants", new Set()), 2, "descendants");
    expect(personIds(flow.nodes)).toEqual([1, 2, 3, 8, 9, 10].map(personKey).sort());
    expect(overlaps(flow.nodes)).toEqual([]);
    const y = (id: number) => flow.nodes.find((n) => n.id === personKey(id))!.position.y;
    expect(y(3)).toBe(y(2));
    expect(y(8)).toBe(y(1));
    expect(y(10)).toBe(y(1));
    expect(y(9)).toBeGreaterThan(y(1) + PERSON_H);
    const covered = new Set(flow.edges.flatMap((e) => e.data!.relationshipIds));
    for (const l of g.links) expect(covered.has(l.id)).toBe(true);
  });
  it("drops partners whose only link is hidden by a collapse", () => {
    const vis = visibleGraph(g, 2, "descendants", new Set([1]));
    expect(vis.people.map((p) => p.id).sort()).toEqual([1, 10, 2, 3].sort());
  });
});

describe("mergeGraph", () => {
  it("adds a fetched sub-graph with generation offsets and no duplicates", () => {
    const base: TreeGraph = { people: [person(1, 0, "root"), person(2, 1, "ancestor", true)], links: [pedigree.links[0]] };
    const extra: TreeGraph = {
      people: [person(2, 0, "root"), person(4, 1), person(6, 2, "ancestor", true)],
      links: [pedigree.links[2], pedigree.links[4]],
    };
    const merged = mergeGraph(base, extra, 2);
    const by = new Map(merged.people.map((p) => [p.id, p]));
    expect(merged.people).toHaveLength(4);
    expect(by.get(2)!.hasMore).toBe(false);
    expect(by.get(2)!.role).toBe("ancestor");
    expect(by.get(4)!.generation).toBe(2);
    expect(by.get(6)!.generation).toBe(3);
    expect(merged.links).toHaveLength(3);
    expect(mergeGraph(merged, extra, 2).links).toHaveLength(3);
  });
});

describe("parent kinds", () => {
  it("keeps separate, dashed edges when a child has a birth parent and an adoptive parent", () => {
    const g: TreeGraph = {
      people: [person(1, 0, "root"), person(2, 1), person(3, 1)],
      links: [parent(2, 1), parent(3, 1, "adopted"), spouse(2, 3, "divorced")],
    };
    const flow = buildFlow(visibleGraph(g, 1, "ancestors", new Set()), 1, "ancestors");
    const adopted = flow.edges.find((e) => e.source === personKey(3) && e.target === personKey(1))!;
    const birth = flow.edges.find((e) => e.source === personKey(2) && e.target === personKey(1))!;
    expect(adopted.className).toBe("holocron-edge-step");
    expect(adopted.data?.category).toBe("step");
    expect(birth.className).toBe("holocron-edge-biological");
    expect(birth.style).toMatchObject({ stroke: DEFAULT_TREE_LAYOUT.biologicalColor });
    expect(adopted.style).toMatchObject({ stroke: DEFAULT_TREE_LAYOUT.stepColor });
    // The divorced couple still gets its own (ended) junction.
    expect(flow.edges.filter((e) => e.className === "holocron-edge-partner holocron-edge-ended")).toHaveLength(2);
    expect(overlaps(flow.nodes)).toEqual([]);
  });
});

describe("layout template", () => {
  // Grandparents 1+2 (married) → children 3 and 4; 3 has partners 5 (married) and 6 (divorced);
  // 3+5 → 7, 3+6 → 8; 4 has a single parent link to child 9 (only parent recorded).
  const g: TreeGraph = {
    people: [person(1, 0, "root"), person(2, 0, "partner"), person(3, 1, "descendant"), person(4, 1, "descendant"), person(5, 1, "partner"),
      person(6, 1, "partner"), person(7, 2, "descendant"), person(8, 2, "descendant"), person(9, 2, "descendant")],
    links: [spouse(1, 2), parent(1, 3), parent(2, 3), parent(1, 4), parent(2, 4), spouse(3, 5), spouse(3, 6, "divorced"),
      parent(3, 7), parent(5, 7), parent(3, 8), parent(6, 8), parent(4, 9)],
  };
  const flowWith = (over: Partial<typeof DEFAULT_TREE_LAYOUT> = {}) =>
    buildFlow(visibleGraph(g, 1, "descendants", new Set()), 1, "descendants", { ...DEFAULT_TREE_LAYOUT, ...over });
  const pos = (f: ReturnType<typeof flowWith>, id: number) => f.nodes.find((n) => n.id === personKey(id))!.position;

  it("maps spacing to Dagre (a generation spans two ranks)", () => {
    expect(dagreSpacing({ nodeSpacing: 80, rankSpacing: 120 })).toEqual({ nodesep: 80, ranksep: 53, edgesep: 27 });
    expect(dagreSpacing({ nodeSpacing: 20, rankSpacing: 20 }).ranksep).toBeGreaterThanOrEqual(8);
  });

  it("keeps every generation on one row, rankSpacing apart, including single-parent children", () => {
    for (const rankSpacing of [80, 120, 200]) {
      const f = flowWith({ rankSpacing });
      const y = (id: number) => pos(f, id).y;
      expect(y(3)).toBe(y(4));
      expect(y(7)).toBe(y(9)); // 9 hangs off a single parent: same row as 7
      expect(y(3) - y(1)).toBeCloseTo(PERSON_H + 2 * dagreSpacing({ nodeSpacing: 80, rankSpacing }).ranksep + UNION_SIZE, 0);
      expect(overlaps(f.nodes)).toEqual([]);
    }
  });

  it("puts at least nodeSpacing between cards on the same row", () => {
    for (const nodeSpacing of [40, 80, 160]) {
      const f = flowWith({ nodeSpacing });
      const row = f.nodes.filter((n) => n.type === "person" && n.position.y === pos(f, 3).y).map((n) => n.position.x).sort((a, b) => a - b);
      for (let i = 1; i < row.length; i++) expect(row[i] - row[i - 1] - PERSON_W).toBeGreaterThanOrEqual(nodeSpacing - 0.5);
    }
  });

  it("styles partner lines apart from parent-child lines", () => {
    const f = flowWith({ edgeStyle: "step", partnerLineStyle: "dashed", strokeWidth: 3 });
    expect(new Set(f.edges.map((e) => e.type))).toEqual(new Set(["family"]));
    expect(new Set(f.edges.map((e) => e.data?.routing))).toEqual(new Set(["step"]));
    expect(f.edges.every((e) => (e.style as { strokeWidth: number }).strokeWidth === 3)).toBe(true);
    const partner = f.edges.filter((e) => e.data?.kind === "partner");
    const child = f.edges.filter((e) => e.data?.kind === "child");
    // 1+2, 3+5, 3+6: two partner lines each.
    expect(partner).toHaveLength(6);
    expect(partner.filter((e) => e.data?.category === "partner")).toHaveLength(4);
    expect(partner.filter((e) => e.className === "holocron-edge-partner holocron-edge-ended")).toHaveLength(2); // divorced
    expect(child.every((e) => !String(e.className ?? "").includes("partner"))).toBe(true);
    // Every partner line carries the configured colour and the dashed pattern.
    expect(partner.filter((e) => e.data?.category === "partner").every((e) => {
      const st = e.style as { stroke: string; strokeDasharray?: string };
      return st.stroke === DEFAULT_TREE_LAYOUT.partnerColor && !!st.strokeDasharray;
    })).toBe(true);
    expect(child).toHaveLength(5);
  });

  it("keeps a plain parent line for parents with no recorded partnership", () => {
    const h: TreeGraph = { people: [person(1, 0, "root"), person(2, 1), person(3, 1)], links: [parent(2, 1), parent(3, 1)] };
    const f = buildFlow(visibleGraph(h, 1, "ancestors", new Set()), 1, "ancestors");
    const lines = f.edges.filter((e) => e.target.startsWith("u-"));
    expect(lines.map((e) => e.data?.kind)).toEqual(["parent", "parent"]);
    expect(lines.every((e) => e.data?.category === "biological")).toBe(true);
  });
});

describe("line tracks", () => {
  it("gives overlapping horizontal runs different tracks, and lone runs the middle", () => {
    // Walter (3) has two partners: 5 (married) and 6 (divorced). Both partner junctions
    // collect a line from Walter, so their horizontal runs overlap and must not share a track.
    const g: TreeGraph = {
      people: [person(3, 0, "root"), person(5, 0, "partner"), person(6, 0, "partner"), person(7, 1, "descendant"), person(8, 1, "descendant")],
      links: [spouse(3, 5), spouse(3, 6, "divorced"), parent(3, 7), parent(5, 7), parent(3, 8), parent(6, 8)],
    };
    const f = buildFlow(visibleGraph(g, 3, "descendants", new Set()), 3, "descendants");
    const into = (u: string) => f.edges.filter((e) => e.target === u && e.data?.kind === "partner");
    const a = into("u-3-5"), b = into("u-3-6");
    expect(a).toHaveLength(2);
    expect(b).toHaveLength(2);
    expect(new Set(a.map((e) => e.data!.track)).size).toBe(1); // one family, one track
    expect(a[0].data!.track).not.toBe(b[0].data!.track);
    expect(a[0].data!.tracks).toBe(2);
    // Each junction has one child straight below it: those runs don't overlap, so one track.
    const down = f.edges.filter((e) => e.data?.kind === "child");
    expect(down.every((e) => e.data!.tracks === 1 && e.data!.track === 0)).toBe(true);
  });
});

describe("line colours and styles", () => {
  const custom = { ...DEFAULT_TREE_LAYOUT, strokeWidth: 3, partnerColor: "#112233", partnerLineStyle: "dotted" as const,
    biologicalColor: "#445566", biologicalLineStyle: "solid" as const, stepColor: "#778899", stepLineStyle: "dashed" as const };

  it("maps each category to its colour and pattern", () => {
    expect(lineAppearance(custom, "biological")).toEqual({ stroke: "#445566", strokeDasharray: undefined });
    expect(lineAppearance(custom, "step")).toEqual({ stroke: "#778899", strokeDasharray: "11 9" });
    expect(lineAppearance(custom, "partner")).toEqual({ stroke: "#112233", strokeDasharray: "0.1 9" });
    expect(lineAppearance(custom, "ended")).toMatchObject({ stroke: "#112233", opacity: 0.6 });
    // Step lines stand out from biological ones by default.
    expect(lineAppearance(DEFAULT_TREE_LAYOUT, "step")).not.toEqual(lineAppearance(DEFAULT_TREE_LAYOUT, "biological"));
  });

  it("styles every edge from its category, and the legend uses the very same strokes", () => {
    const g: TreeGraph = {
      people: [person(1, 0, "root"), person(2, 0, "partner"), person(3, 1, "descendant"), person(4, 1, "descendant"), person(5, 1, "descendant"), person(6, 0, "partner")],
      links: [spouse(1, 2), parent(1, 3), parent(2, 3), parent(1, 4, "step"), parent(2, 4, "step"), parent(1, 5), parent(6, 5, "adopted"), spouse(1, 6, "separated")],
    };
    const f = buildFlow(visibleGraph(g, 1, "descendants", new Set()), 1, "descendants", custom);
    const legend = new Map(legendItems(custom).map((i) => [i.category, i.appearance]));
    for (const e of f.edges) {
      const want = legend.get(e.data!.category)!;
      expect(e.style).toMatchObject({ stroke: want.stroke, strokeDasharray: want.strokeDasharray, strokeWidth: 3 });
    }
    const cats = (child: number) => f.edges.filter((e) => e.target === personKey(child)).map((e) => e.data!.category).sort();
    expect(cats(3)).toEqual(["biological"]); // through the couple junction
    expect(cats(4)).toEqual(["step"]); // both step parents: junction line is step
    expect(cats(5)).toEqual(["biological", "step"]); // birth + adoptive parent: separate lines
    expect(legendItems(custom).map((i) => i.label)).toEqual(["Biological", "Step", "Partner", "Ended"]);
  });
});
