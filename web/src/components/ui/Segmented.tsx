import { useId, type ReactNode } from "react";

/**
 * A single-select segmented control built on native radio inputs, so it is a real
 * radio group for keyboards (arrow keys) and screen readers.
 */
export function Segmented<T extends string>({
  label, value, onChange, options, hint, name, hideLabel = false,
}: {
  label: string;
  value: T;
  onChange: (v: T) => void;
  options: { value: T; label: string }[];
  hint?: ReactNode;
  name?: string;
  /** Keep the legend for screen readers only. */
  hideLabel?: boolean;
}) {
  const gen = useId();
  const group = name ?? gen;
  return (
    <fieldset className="space-y-1">
      <legend className={hideLabel ? "sr-only" : "mb-1 block text-sm font-medium text-stone-700 dark:text-stone-300"}>{label}</legend>
      <div className="inline-flex w-full rounded-lg bg-stone-100 p-1 ring-1 ring-inset ring-stone-200 dark:bg-stone-800 dark:ring-stone-700 sm:w-auto">
        {options.map((o) => {
          const checked = o.value === value;
          return (
            <label key={o.value}
              className={`relative flex-1 cursor-pointer select-none rounded-md px-4 py-1.5 text-center text-sm font-medium transition focus-within:ring-2 focus-within:ring-brand-500 sm:flex-none ${
                checked ? "bg-white text-stone-900 shadow-sm dark:bg-stone-950 dark:text-stone-100" : "text-stone-500 hover:text-stone-800 dark:text-stone-400 dark:hover:text-stone-200"}`}>
              <input type="radio" name={group} value={o.value} checked={checked} onChange={() => onChange(o.value)} className="sr-only" />
              {o.label}
            </label>
          );
        })}
      </div>
      {hint && <p className="text-xs text-stone-500">{hint}</p>}
    </fieldset>
  );
}
