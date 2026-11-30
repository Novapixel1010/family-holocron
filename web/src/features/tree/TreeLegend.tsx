import { useEffect, useRef, useState } from "react";
import type { TreeLayout } from "@/api/types";
import { legendItems, type LineAppearance } from "./graph";

/** A short line drawn with exactly the stroke the tree uses. */
export function LineSwatch({ appearance, width }: { appearance: LineAppearance; width: number }) {
  return (
    <svg width="30" height="10" viewBox="0 0 30 10" aria-hidden="true" className="shrink-0">
      <line x1="3" y1="5" x2="27" y2="5" stroke={appearance.stroke} strokeWidth={Math.min(width, 4)} strokeLinecap="round"
        strokeDasharray={appearance.strokeDasharray} opacity={appearance.opacity} />
    </svg>
  );
}

function Items({ layout, className }: { layout: TreeLayout; className: string }) {
  return (
    <ul className={className}>
      {legendItems(layout).map((i) => (
        <li key={i.category} title={i.description} className="flex items-center gap-1.5 whitespace-nowrap">
          <LineSwatch appearance={i.appearance} width={layout.strokeWidth} />
          <span>{i.label}</span>
          <span className="sr-only">: {i.description}</span>
        </li>
      ))}
    </ul>
  );
}

/**
 * The key for the tree's lines, derived from the active layout template, so it always
 * matches what is drawn. Inline on wide screens; a toggle on narrow ones.
 */
export function TreeLegend({ layout }: { layout: TreeLayout }) {
  const [open, setOpen] = useState(false);
  const wrap = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const outside = (e: PointerEvent) => { if (!wrap.current?.contains(e.target as Node)) setOpen(false); };
    const esc = (e: KeyboardEvent) => { if (e.key === "Escape") setOpen(false); };
    document.addEventListener("pointerdown", outside, true);
    document.addEventListener("keydown", esc);
    return () => { document.removeEventListener("pointerdown", outside, true); document.removeEventListener("keydown", esc); };
  }, [open]);
  return (
    <div className="space-y-1" role="group" aria-labelledby="tree-legend-label">
      <span id="tree-legend-label" className="block text-sm font-medium text-stone-700 dark:text-stone-300">Key</span>
      <Items layout={layout} className="hidden h-[38px] items-center gap-4 rounded-lg bg-stone-100 px-3 text-xs text-stone-700 dark:bg-stone-800 dark:text-stone-200 xl:flex" />
      <div ref={wrap} className="relative xl:hidden">
        <button type="button" aria-expanded={open} aria-controls="tree-legend-popover" onClick={() => setOpen((o) => !o)}
          className="flex h-[38px] items-center gap-2 rounded-lg bg-stone-100 px-3 text-sm font-medium text-stone-700 hover:bg-stone-200 dark:bg-stone-800 dark:text-stone-200 dark:hover:bg-stone-700">
          <span className="flex -space-x-2">
            {legendItems(layout).slice(0, 3).map((i) => <LineSwatch key={i.category} appearance={i.appearance} width={layout.strokeWidth} />)}
          </span>
          {open ? "Hide key" : "Show key"}
        </button>
        {open && (
          <div id="tree-legend-popover" className="absolute right-0 top-full z-40 mt-2 rounded-lg bg-white p-3 shadow-lg ring-1 ring-stone-200 dark:bg-stone-900 dark:ring-stone-700 sm:left-0 sm:right-auto">
            <Items layout={layout} className="grid gap-2 text-sm text-stone-700 dark:text-stone-200" />
          </div>
        )}
      </div>
    </div>
  );
}
