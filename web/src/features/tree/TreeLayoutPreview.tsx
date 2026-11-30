import { useEffect, useMemo } from "react";
import { Background, BackgroundVariant, ReactFlow, ReactFlowProvider, useReactFlow, type EdgeTypes, type NodeTypes } from "@xyflow/react";
import "@xyflow/react/dist/style.css";
import "./tree.css";
import type { GraphLink, GraphPerson, Sex, TreeLayout } from "@/api/types";
import { buildFlow, legendItems, visibleGraph, type TreeGraph } from "./graph";
import { LineSwatch } from "./TreeLegend";
import { FamilyEdge } from "./FamilyEdge";
import { PersonNode } from "./PersonNode";
import { TreeActionsContext, type TreeActions } from "./TreeContext";
import { UnionNode } from "./UnionNode";

const nodeTypes: NodeTypes = { person: PersonNode, union: UnionNode };
const edgeTypes: EdgeTypes = { family: FamilyEdge };

let relId = 1;
const person = (id: number, given: string, sex: Sex, born: number, generation: number, role: GraphPerson["role"] = "descendant", died?: number): GraphPerson => ({
  id, name: `${given} Hale`, givenName: given, middleName: "", surname: "Hale", sex,
  birthDate: String(born), deathDate: died ? String(died) : "", birthYear: born, deathYear: died ?? 0, living: !died,
  portraitMediaId: null, hasAbout: false, generation, role, hasMore: false,
});
const parent = (p: number, c: number, subtype = "biological"): GraphLink => ({ id: relId++, type: "parent", source: p, target: c, subtype });
const spouse = (a: number, b: number, subtype = "married"): GraphLink => ({ id: relId++, type: "spouse", source: a, target: b, subtype });

/** A small family showing every kind of line: couples, a second (divorced) partner, an adoption, a stepchild. */
const SAMPLE: TreeGraph = {
  people: [
    person(1, "Arthur", "M", 1890, 0, "root", 1961), person(2, "Edith", "F", 1894, 0, "partner", 1970),
    person(3, "Walter", "M", 1920, 1), person(4, "Mary", "F", 1923, 1),
    person(5, "Agnes", "F", 1922, 1, "partner"), person(6, "Joan", "F", 1925, 1, "partner"),
    person(7, "Rose", "F", 1950, 2), person(8, "Tom", "M", 1948, 2), person(9, "Lily", "F", 1955, 2), person(10, "Sam", "M", 1946, 2),
  ],
  links: [spouse(1, 2), parent(1, 3), parent(2, 3), parent(1, 4), parent(2, 4),
    spouse(3, 6, "divorced"), parent(3, 8), parent(6, 8), spouse(3, 5), parent(3, 7), parent(5, 7), parent(4, 9, "adopted"), parent(3, 10, "step")],
};

const actions: TreeActions = {
  direction: "descendants", selectedId: null, loadingId: null, collapsed: new Set(),
  onSelect: () => {}, onToggle: () => {}, onFocus: () => {},
};

function Canvas({ layout }: { layout: TreeLayout }) {
  const flow = useMemo(() => buildFlow(visibleGraph(SAMPLE, 1, "descendants", new Set()), 1, "descendants", layout), [layout]);
  const rf = useReactFlow();
  useEffect(() => {
    const id = requestAnimationFrame(() => rf.fitView({ padding: 0.08, duration: 200 }));
    return () => cancelAnimationFrame(id);
  }, [flow, rf]);
  return (
    <ReactFlow className="holocron-flow" nodes={flow.nodes} edges={flow.edges} nodeTypes={nodeTypes} edgeTypes={edgeTypes} colorMode="system"
      nodesDraggable={false} nodesConnectable={false} nodesFocusable={false} edgesFocusable={false} elementsSelectable={false}
      panOnDrag={false} zoomOnScroll={false} zoomOnPinch={false} zoomOnDoubleClick={false} preventScrolling={false}
      disableKeyboardA11y minZoom={0.05} proOptions={{ hideAttribution: true }}>
      <Background variant={BackgroundVariant.Dots} gap={24} size={1} />
    </ReactFlow>
  );
}

/** Live, non-interactive preview of a layout template on a sample family. */
export default function TreeLayoutPreview({ layout }: { layout: TreeLayout }) {
  return (
    <div className="space-y-2">
      <div className="rounded-lg bg-stone-100 px-3 py-2 dark:bg-stone-800" aria-label="Key preview">
        <ul className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-stone-700 dark:text-stone-200">
          {legendItems(layout).map((i) => (
            <li key={i.category} title={i.description} className="flex items-center gap-1.5"><LineSwatch appearance={i.appearance} width={layout.strokeWidth} />{i.label}</li>
          ))}
        </ul>
      </div>
    <div className="h-80 overflow-hidden rounded-xl ring-1 ring-stone-200 dark:ring-stone-800 sm:h-96" role="img"
      aria-label="Preview of the tree layout on a sample family">
      <TreeActionsContext.Provider value={actions}>
        <ReactFlowProvider><Canvas layout={layout} /></ReactFlowProvider>
      </TreeActionsContext.Provider>
    </div>
    </div>
  );
}
