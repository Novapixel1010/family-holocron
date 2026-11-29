import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type RefObject, type SyntheticEvent } from "react";
import { createPortal } from "react-dom";
import { useStore } from "@xyflow/react";
import type { GraphPerson } from "@/api/types";
import { useTreeActions } from "./TreeContext";

const stop = (e: SyntheticEvent) => e.stopPropagation();
// Stop every event React Flow listens for, so the card isn't selected and the pane doesn't pan.
const stopAll = { onClick: stop, onDoubleClick: stop, onMouseDown: stop, onPointerDown: stop, onTouchStart: stop };

const ITEMS = [
  { kind: "spouse" as const, label: "Add Partner" },
  { kind: "child" as const, label: "Add Child" },
];

/** The "+" button on a tree card and its Add Partner / Add Child menu. */
export function QuickAddButton({ person, className = "" }: { person: GraphPerson; className?: string }) {
  const [open, setOpen] = useState(false);
  const btn = useRef<HTMLButtonElement>(null);
  const close = (refocus: boolean) => {
    setOpen(false);
    if (refocus) btn.current?.focus();
  };
  return (
    <>
      <button ref={btn} type="button" {...stopAll}
        onClick={(e) => { e.stopPropagation(); setOpen((o) => !o); }}
        aria-label={`Add a partner or child for ${person.name}`} title="Add partner or child"
        aria-haspopup="menu" aria-expanded={open}
        className={`nodrag nopan flex h-6 w-6 items-center justify-center rounded-md text-base font-semibold leading-none text-stone-400 opacity-70 hover:bg-stone-100 hover:text-brand-700 group-hover:opacity-100 focus-visible:opacity-100 dark:hover:bg-stone-800 ${open ? "!opacity-100 bg-stone-100 text-brand-700 dark:bg-stone-800" : ""} ${className}`}>
        +
      </button>
      {open && <Menu person={person} anchor={btn} onClose={close} />}
    </>
  );
}

function Menu({ person, anchor, onClose }: { person: GraphPerson; anchor: RefObject<HTMLButtonElement>; onClose: (refocus: boolean) => void }) {
  const { onQuickAdd } = useTreeActions();
  const menu = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState<{ top: number; left: number } | null>(null);
  // The menu is portaled (so neighbouring cards can't cover it); close it when the canvas moves.
  const transform = useStore((s) => s.transform);
  const initial = useRef(transform);

  useLayoutEffect(() => {
    const r = anchor.current?.getBoundingClientRect();
    if (!r) return;
    const width = 160;
    setPos({ top: r.bottom + 4, left: Math.max(8, Math.min(r.right - width, window.innerWidth - width - 8)) });
  }, [anchor]);
  useEffect(() => { menu.current?.querySelector<HTMLElement>("[role=menuitem]")?.focus(); }, [pos]);
  useEffect(() => {
    const t = initial.current;
    if (transform[0] !== t[0] || transform[1] !== t[1] || transform[2] !== t[2]) onClose(false);
  }, [transform, onClose]);
  useEffect(() => {
    const outside = (e: PointerEvent) => {
      const t = e.target as Node;
      if (!menu.current?.contains(t) && !anchor.current?.contains(t)) onClose(false);
    };
    const esc = (e: globalThis.KeyboardEvent) => { if (e.key === "Escape") { e.stopPropagation(); onClose(true); } };
    const gone = () => onClose(false);
    document.addEventListener("pointerdown", outside, true);
    document.addEventListener("keydown", esc, true);
    window.addEventListener("resize", gone);
    return () => {
      document.removeEventListener("pointerdown", outside, true);
      document.removeEventListener("keydown", esc, true);
      window.removeEventListener("resize", gone);
    };
  }, [anchor, onClose]);

  const onKeyDown = (e: KeyboardEvent) => {
    const items = Array.from(menu.current?.querySelectorAll<HTMLElement>("[role=menuitem]") ?? []);
    const i = items.indexOf(document.activeElement as HTMLElement);
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      items[(i + (e.key === "ArrowDown" ? 1 : items.length - 1)) % items.length]?.focus();
    } else if (e.key === "Home" || e.key === "End") {
      e.preventDefault();
      items[e.key === "Home" ? 0 : items.length - 1]?.focus();
    } else if (e.key === "Tab") {
      onClose(false);
    }
    e.stopPropagation();
  };

  return createPortal(
    <div ref={menu} role="menu" aria-label={`Add to ${person.name}`} {...stopAll} onKeyDown={onKeyDown}
      style={{ position: "fixed", top: pos?.top ?? -9999, left: pos?.left ?? -9999, width: 160 }}
      className="z-40 overflow-hidden rounded-lg bg-white py-1 text-sm shadow-lg ring-1 ring-stone-200 dark:bg-stone-900 dark:ring-stone-700">
      {ITEMS.map((it) => (
        <button key={it.kind} type="button" role="menuitem"
          onClick={(e) => { e.stopPropagation(); onClose(false); onQuickAdd?.(person, it.kind); }}
          className="block w-full px-3 py-2 text-left font-medium text-stone-700 hover:bg-stone-100 focus:bg-stone-100 focus:outline-none dark:text-stone-200 dark:hover:bg-stone-800 dark:focus:bg-stone-800">
          {it.label}
        </button>
      ))}
    </div>,
    document.body,
  );
}
