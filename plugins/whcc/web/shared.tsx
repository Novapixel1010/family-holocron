import type { ReactNode } from "react";
import type { Permission, WhccStatus } from "./api";

/** A yes/no configuration indicator. Shows presence only, never a value. */
export function StatusDot({ ok, children }: { ok: boolean; children: ReactNode }) {
  return (
    <div className="flex items-start gap-2 text-sm">
      <span aria-hidden className={`mt-1.5 inline-block h-2 w-2 shrink-0 rounded-full ${ok ? "bg-brand-500" : "bg-amber-500"}`} />
      <span>{children}</span>
    </div>
  );
}

export function Notice({ tone = "amber", title, children }: { tone?: "amber" | "stone" | "red"; title?: string; children: ReactNode }) {
  const t = {
    amber: "bg-amber-50 text-amber-900 ring-amber-200 dark:bg-amber-950/40 dark:text-amber-100 dark:ring-amber-900",
    stone: "bg-stone-50 text-stone-800 ring-stone-200 dark:bg-stone-900 dark:text-stone-200 dark:ring-stone-800",
    red: "bg-red-50 text-red-900 ring-red-200 dark:bg-red-950/40 dark:text-red-100 dark:ring-red-900",
  }[tone];
  return (
    <div role="status" className={`rounded-lg px-4 py-3 text-sm ring-1 ${t}`}>
      {title && <p className="font-medium">{title}</p>}
      <div className={title ? "mt-1" : ""}>{children}</div>
    </div>
  );
}

/** Explains why this account can't place orders (restricted users keep view/edit). */
export function RestrictionNotice({ permission }: { permission: Permission }) {
  if (permission.canPlaceOrder) return null;
  return (
    <Notice title="Order placement is restricted for your account">
      {permission.reason || "You can view albums, but placing orders is not available to your account."}
    </Notice>
  );
}

export function NotConfiguredNotice({ status }: { status: WhccStatus }) {
  if (status.stopped) {
    return <Notice tone="red" title="WHCC calls are stopped">{status.stopped} Restart the server after fixing the key.</Notice>;
  }
  if (!status.keyConfigured) {
    return (
      <Notice title="WHCC isn't connected yet">
        Albums can be drafted, but prices, the WHCC editor and orders need <code className="font-mono">{status.keyEnv}</code> set on the server.
      </Notice>
    );
  }
  return null;
}
