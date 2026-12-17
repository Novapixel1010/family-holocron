import type { Address, EditorState, OrderState, Price, SizeKey } from "./api";

export const SIZES: { key: SizeKey; label: string }[] = [
  { key: "10x10", label: "10x10" },
  { key: "11x14_h", label: "11x14 H" },
  { key: "11x14_v", label: "11x14 V" },
  { key: "12x12", label: "12x12" },
  { key: "9x12_h", label: "9x12 H" },
  { key: "9x12_v", label: "9x12 V" },
];

export const sizeLabel = (k: string) => SIZES.find((s) => s.key === k)?.label ?? k;

/** WHCC cover template names follow "<size> - Cover <variant>.psd". */
export function coverTemplateSuggestions(size: string): string[] {
  const l = sizeLabel(size);
  return ["A", "AA", "B", "BB"].map((v) => `${l} - Cover ${v}.psd`);
}

/** Formats a WHCC price ({value, code} or {value, currency}). */
export function money(p: Price | null | undefined): string {
  if (!p || p.value === undefined || p.value === null || p.value === "") return "—";
  const n = Number(p.value);
  const cur = p.code ?? p.currency ?? "USD";
  if (!Number.isFinite(n)) return `${p.value} ${cur}`;
  try {
    return new Intl.NumberFormat("en-US", { style: "currency", currency: cur }).format(n);
  } catch {
    return `${n.toFixed(2)} ${cur}`;
  }
}

export const ORDER_STATE: Record<OrderState, { label: string; tone: "stone" | "brand" | "amber" | "red" }> = {
  draft: { label: "Draft", tone: "stone" },
  prepared: { label: "Prepared", tone: "brand" },
  submitted: { label: "Submitted", tone: "brand" },
  failed: { label: "Failed", tone: "red" },
};

export const EDITOR_STATE: Record<EditorState, { label: string; tone: "stone" | "brand" | "amber" | "red" }> = {
  not_started: { label: "Not designed yet", tone: "stone" },
  in_editor: { label: "In WHCC's editor", tone: "amber" },
  finished: { label: "Design finished", tone: "brand" },
};

export const emptyAddress: Address = { name: "", addr1: "", addr2: "", city: "", state: "", zip: "", country: "US" };

/** Address fields WHCC needs that are still empty. */
export function missingAddress(a: Address): string[] {
  const need: [keyof Address, string][] = [["name", "name"], ["addr1", "street"], ["city", "city"], ["state", "state"], ["zip", "ZIP"], ["country", "country"]];
  return need.filter(([k]) => !String(a[k] ?? "").trim()).map(([, l]) => l);
}
