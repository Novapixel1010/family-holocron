import { lazy, Suspense, useEffect, useId, useState, type ReactNode } from "react";
import { useTreeLayout, useUpdateTreeLayout } from "@/api/hooks";
import type { LineStyle, TreeLayout } from "@/api/types";
import { Button } from "@/components/ui/Button";
import { inputClass } from "@/components/ui/Field";
import { Card } from "@/components/ui/Page";
import { Segmented } from "@/components/ui/Segmented";
import { ErrorState, InlineError, LoadingState } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { formatDateTime } from "@/lib/dates";
import { userLabel } from "@/lib/format";
import { ApiError } from "@/api/client";

const TreeLayoutPreview = lazy(() => import("@/features/tree/TreeLayoutPreview"));

const EDGE_STYLES: { value: TreeLayout["edgeStyle"]; label: string }[] = [
  { value: "smoothstep", label: "Rounded" }, { value: "step", label: "Right-angle" }, { value: "straight", label: "Straight" },
];
const LINE_STYLES: { value: LineStyle; label: string }[] = [
  { value: "solid", label: "Solid" }, { value: "dashed", label: "Dashed" }, { value: "dotted", label: "Dotted" },
];

const pick = (l: TreeLayout): TreeLayout => ({
  nodeSpacing: l.nodeSpacing, rankSpacing: l.rankSpacing, edgeStyle: l.edgeStyle, strokeWidth: l.strokeWidth,
  partnerColor: l.partnerColor, partnerLineStyle: l.partnerLineStyle,
  biologicalColor: l.biologicalColor, biologicalLineStyle: l.biologicalLineStyle,
  stepColor: l.stepColor, stepLineStyle: l.stepLineStyle,
});

const HEX = /^#[0-9a-f]{6}$/i;

/** Colour + pattern for one kind of line. */
function LineControl({ title, hint, color, style, colorError, onColor, onStyle }: {
  title: string; hint: string; color: string; style: LineStyle; colorError?: string; onColor: (c: string) => void; onStyle: (s: LineStyle) => void;
}) {
  const id = useId();
  const [text, setText] = useState(color);
  useEffect(() => setText(color), [color]);
  const bad = !HEX.test(text);
  return (
    <fieldset className="space-y-2 rounded-lg p-3 ring-1 ring-stone-200 dark:ring-stone-800">
      <legend className="px-1 text-sm font-medium text-stone-700 dark:text-stone-300">{title}</legend>
      <p className="text-xs text-stone-500">{hint}</p>
      <div className="flex items-center gap-2">
        <input type="color" aria-label={`${title} colour`} value={HEX.test(color) ? color : "#000000"} onChange={(e) => onColor(e.target.value)}
          className="h-9 w-11 cursor-pointer rounded-md border-0 bg-transparent p-0" />
        <input id={id} aria-label={`${title} colour (hex)`} value={text} maxLength={7} spellCheck={false}
          onChange={(e) => { setText(e.target.value); if (HEX.test(e.target.value)) onColor(e.target.value.toLowerCase()); }}
          className={`${inputClass} w-28 font-mono text-xs ${bad || colorError ? "ring-red-400" : ""}`} />
      </div>
      <div>
        <Segmented label={`${title} pattern`} hideLabel value={style} options={LINE_STYLES} onChange={onStyle} />
      </div>
      {(bad || colorError) && <p className="text-xs text-red-600 dark:text-red-400">{colorError ?? "Use a colour like #a1b2c3."}</p>}
    </fieldset>
  );
}
const same = (a: TreeLayout, b: TreeLayout) => JSON.stringify(pick(a)) === JSON.stringify(pick(b));

function Slider({ label, value, min, max, step, unit, hint, error, onChange }: {
  label: string; value: number; min: number; max: number; step: number; unit: string; hint: ReactNode; error?: string; onChange: (v: number) => void;
}) {
  const id = useId();
  return (
    <div className="space-y-1">
      <div className="flex items-baseline justify-between gap-2">
        <label htmlFor={id} className="text-sm font-medium text-stone-700 dark:text-stone-300">{label}</label>
        <output htmlFor={id} className="tabular-nums text-sm text-stone-600 dark:text-stone-400">{value} {unit}</output>
      </div>
      <input id={id} type="range" min={min} max={max} step={step} value={value} onChange={(e) => onChange(Number(e.target.value))}
        className="w-full accent-brand-600" aria-describedby={`${id}-hint`} />
      <p id={`${id}-hint`} className={`text-xs ${error ? "text-red-600 dark:text-red-400" : "text-stone-500"}`}>{error ?? hint}</p>
    </div>
  );
}

/** Admin settings: the family tree layout template every user's tree uses. */
export function TreeLayoutSection() {
  const q = useTreeLayout();
  const update = useUpdateTreeLayout();
  const toast = useToast();
  const [form, setForm] = useState<TreeLayout | null>(null);
  useEffect(() => { if (q.data && !form) setForm(pick(q.data)); }, [q.data, form]);
  if (q.isPending || !form) return q.isError ? <ErrorState error={q.error} onRetry={() => q.refetch()} /> : <LoadingState />;
  if (q.isError) return <ErrorState error={q.error} onRetry={() => q.refetch()} />;
  const saved = q.data;
  const dirty = !same(form, saved);
  const atDefaults = same(form, saved.defaults);
  const fields = update.error instanceof ApiError ? update.error.fields : {};
  const set = <K extends keyof TreeLayout>(k: K, v: TreeLayout[K]) => setForm({ ...form, [k]: v });

  const save = async () => {
    try {
      const out = await update.mutateAsync(form);
      setForm(pick(out));
      toast("Tree layout saved for everyone");
    } catch { /* inline */ }
  };

  return (
    <Card>
      <h2 className="mb-1 font-semibold">Tree layout</h2>
      <p className="mb-4 text-sm text-stone-500">
        The layout template every family member’s tree is drawn with, including the colour and pattern of each kind of line. The key above the tree follows these settings automatically.
      </p>
      <div className="grid gap-6 lg:grid-cols-[minmax(0,20rem)_minmax(0,1fr)]">
        <div className="space-y-5">
          <Slider label="Space between cards" value={form.nodeSpacing} min={20} max={300} step={5} unit="px" error={fields.nodeSpacing}
            hint="Horizontal gap between people side by side." onChange={(v) => set("nodeSpacing", v)} />
          <Slider label="Space between generations" value={form.rankSpacing} min={60} max={400} step={5} unit="px" error={fields.rankSpacing}
            hint="Vertical gap from one generation’s cards to the next." onChange={(v) => set("rankSpacing", v)} />
          <Segmented label="Line routing" value={form.edgeStyle} options={EDGE_STYLES} onChange={(v) => set("edgeStyle", v)} />
          <Slider label="Line thickness" value={form.strokeWidth} min={1} max={6} step={1} unit="px" error={fields.strokeWidth}
            hint="Applies to every line in the tree." onChange={(v) => set("strokeWidth", v)} />
        </div>
        <div className="min-w-0 space-y-2">
          <div className="flex items-center justify-between text-sm">
            <span className="font-medium text-stone-700 dark:text-stone-300">Preview</span>
            {dirty && <span className="rounded-full bg-amber-100 px-2 py-0.5 text-xs font-medium text-amber-800 dark:bg-amber-900/50 dark:text-amber-200">Unsaved changes</span>}
          </div>
          <Suspense fallback={<LoadingState className="h-80" label="Loading preview…" />}>
            <TreeLayoutPreview layout={form} />
          </Suspense>
        </div>
      </div>
      <h3 className="mb-2 mt-6 text-sm font-semibold text-stone-800 dark:text-stone-200">Line colours &amp; patterns</h3>
      <div className="grid gap-3 md:grid-cols-3">
        <LineControl title="Partner / spouse" hint="Lines joining partners. Ended partnerships (divorced, separated) use this colour, faded and dotted."
          color={form.partnerColor} style={form.partnerLineStyle} colorError={fields.partnerColor}
          onColor={(c) => set("partnerColor", c)} onStyle={(v) => set("partnerLineStyle", v)} />
        <LineControl title="Biological parent–child" hint="Biological (and unspecified) parents to their children."
          color={form.biologicalColor} style={form.biologicalLineStyle} colorError={fields.biologicalColor}
          onColor={(c) => set("biologicalColor", c)} onStyle={(v) => set("biologicalLineStyle", v)} />
        <LineControl title="Step & non-biological" hint="Step, adopted, foster and guardian parents to their children."
          color={form.stepColor} style={form.stepLineStyle} colorError={fields.stepColor}
          onColor={(c) => set("stepColor", c)} onStyle={(v) => set("stepLineStyle", v)} />
      </div>
      <InlineError error={update.error} />
      <div className="mt-5 flex flex-col-reverse gap-3 border-t border-stone-200 pt-4 dark:border-stone-800 sm:flex-row sm:items-center sm:justify-between">
        <p className="text-xs text-stone-500">
          {saved.updatedAt ? <>Last changed {formatDateTime(saved.updatedAt)} by {userLabel(saved.updatedBy)}</> : "Using the built-in defaults."}
        </p>
        <div className="flex flex-wrap gap-2">
          <Button onClick={() => setForm(pick(saved.defaults))} disabled={atDefaults}>Restore Defaults</Button>
          <Button onClick={() => setForm(pick(saved))} disabled={!dirty}>Discard changes</Button>
          <Button variant="primary" onClick={save} disabled={!dirty} loading={update.isPending}>Save layout</Button>
        </div>
      </div>
    </Card>
  );
}
