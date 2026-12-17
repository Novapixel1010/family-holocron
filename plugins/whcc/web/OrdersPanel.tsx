import { useEffect, useState } from "react";
import { ApiError } from "@/api/client";
import { Button } from "@/components/ui/Button";
import { Field, inputClass, TextArea, TextInput } from "@/components/ui/Field";
import { ConfirmDialog, Modal } from "@/components/ui/Modal";
import { Badge, Card } from "@/components/ui/Page";
import { EmptyState, ErrorState, InlineError, LoadingState } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { formatDateTime } from "@/lib/dates";
import { userLabel } from "@/lib/format";
import { useOrderMutations, useOrders, type Album, type OrderInput, type OrderPrep, type Permission } from "./api";
import { emptyAddress, money, ORDER_STATE } from "./model";
import { Notice, RestrictionNotice } from "./shared";

const sent = (o: OrderPrep) => o.state === "submitted" || !!o.idempotencyKey || !!o.submissionId;

export function OrdersPanel({ album, canEdit, permission, keyConfigured, accountName }: {
  album: Album; canEdit: boolean; permission: Permission; keyConfigured: boolean; accountName: string;
}) {
  const orders = useOrders(album.id);
  const [form, setForm] = useState<{ open: boolean; order?: OrderPrep }>({ open: false });
  const latestOptions = orders.data?.find((o) => o.pricingSnapshot.shippingOptions?.length)?.pricingSnapshot.shippingOptions ?? [];

  return (
    <section aria-labelledby="whcc-orders" className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 id="whcc-orders" className="text-lg font-semibold">Orders</h2>
        {canEdit && <Button size="sm" onClick={() => setForm({ open: true })}>+ Stage an order</Button>}
      </div>
      <p className="text-sm text-stone-500 dark:text-stone-400">
        Orders are staged here and placed on <strong className="font-medium text-stone-700 dark:text-stone-200">{accountName}</strong>. There is no checkout: nothing is charged here.
      </p>
      {canEdit && <RestrictionNotice permission={permission} />}
      {orders.isPending ? <LoadingState label="Loading orders…" /> : orders.isError ? <ErrorState error={orders.error} onRetry={() => orders.refetch()} /> : orders.data.length === 0 ? (
        <EmptyState icon="✉" title="No orders staged">Stage an order to check the price and shipping before placing it.</EmptyState>
      ) : (
        <div className="space-y-3">
          {orders.data.map((o) => <OrderCard key={o.id} order={o} canEdit={canEdit} permission={permission} keyConfigured={keyConfigured} accountName={accountName} onEdit={() => setForm({ open: true, order: o })} />)}
        </div>
      )}
      <OrderForm open={form.open} order={form.order} albumId={album.id} shippingOptions={form.order?.pricingSnapshot.shippingOptions?.length ? form.order.pricingSnapshot.shippingOptions : latestOptions} onClose={() => setForm({ open: false })} />
    </section>
  );
}

function OrderCard({ order: o, canEdit, permission, keyConfigured, accountName, onEdit }: {
  order: OrderPrep; canEdit: boolean; permission: Permission; keyConfigured: boolean; accountName: string; onEdit: () => void;
}) {
  const toast = useToast();
  const m = useOrderMutations();
  const [confirm, setConfirm] = useState<"submit" | "delete" | null>(null);
  const [err, setErr] = useState<unknown>(null);
  const st = ORDER_STATE[o.state];
  const total = o.pricingSnapshot.totalPrice;
  const run = async (fn: () => Promise<unknown>, ok: string) => {
    setErr(null);
    try { await fn(); toast(ok); setConfirm(null); } catch (e) { setErr(e); }
  };
  const r = o.recipient;

  return (
    <Card className="space-y-3">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="font-medium">Order #{o.id}</h3>
            <Badge tone={st.tone}>{st.label}</Badge>
            {o.submissionStatus && <Badge tone={o.submissionStatus === "placed" ? "brand" : o.state === "failed" ? "red" : "amber"}>WHCC: {o.submissionStatus}</Badge>}
          </div>
          <p className="mt-1 text-sm text-stone-600 dark:text-stone-300">
            {o.quantity} × {o.catalogSnapshot.sizeLabel ?? "album"} to {r.name || "—"}{r.city ? `, ${r.city}` : ""}{r.state ? ` ${r.state}` : ""}
          </p>
        </div>
        <div className="text-right">
          <div className="text-lg font-semibold">{total ? money(total.total ?? total) : "—"}</div>
          <div className="text-xs text-stone-500">{total ? "WHCC total" : "Not priced yet"}</div>
        </div>
      </div>

      {o.catalogSnapshot.catalogPrice && (
        <p className="text-xs text-stone-500">
          Catalog price {money(o.catalogSnapshot.catalogPrice)} for {o.quantity}{o.catalogSnapshot.priceExcludes?.length ? ` (excludes ${o.catalogSnapshot.priceExcludes.join(", ")})` : ""}.
          {o.pricingSnapshot.calculatedAt && ` Priced ${formatDateTime(o.pricingSnapshot.calculatedAt)}.`}
        </p>
      )}

      {o.state !== "submitted" && o.validation.issues.length > 0 && (
        <Notice title="Before this can be placed">
          <ul className="list-disc space-y-0.5 pl-5">{o.validation.issues.map((i) => <li key={i}>{i}</li>)}</ul>
        </Notice>
      )}
      {o.error && <Notice tone="red" title={o.state === "failed" ? "WHCC did not accept this order" : "Last attempt failed"}>{o.error}</Notice>}

      {o.submissionId && (
        <dl className="grid gap-x-4 gap-y-1 text-xs text-stone-600 dark:text-stone-400 sm:grid-cols-2">
          <div><dt className="inline font-medium">Submission: </dt><dd className="inline font-mono">{o.submissionId}</dd></div>
          {o.orders.map((x) => <div key={x.confirmationId}><dt className="inline font-medium">Order {x.status}: </dt><dd className="inline font-mono">{x.confirmationId}</dd></div>)}
          {o.lastEvent && <div><dt className="inline font-medium">Last event: </dt><dd className="inline">{o.lastEvent}</dd></div>}
          {o.submittedAt && <div><dt className="inline font-medium">Placed by: </dt><dd className="inline">{userLabel(o.submittedBy)} · {formatDateTime(o.submittedAt)}</dd></div>}
        </dl>
      )}

      {canEdit && (
        <div className="flex flex-wrap items-center gap-2 border-t border-stone-100 pt-3 dark:border-stone-800">
          {!sent(o) && <Button size="sm" onClick={onEdit}>Edit</Button>}
          {!sent(o) && (
            <Button size="sm" onClick={() => run(() => m.prepare.mutateAsync(o.id), "Order checked with WHCC")} loading={m.prepare.isPending} disabled={!keyConfigured}>
              {o.state === "prepared" ? "Re-check" : "Check price & readiness"}
            </Button>
          )}
          {o.state === "prepared" && !sent(o) && (permission.canPlaceOrder ? (
            <Button size="sm" variant="primary" onClick={() => { setErr(null); setConfirm("submit"); }}>Place order…</Button>
          ) : (
            <Button size="sm" variant="primary" disabled title="Order placement is restricted for your account" aria-describedby={`whcc-restricted-${o.id}`}>Place order</Button>
          ))}
          {sent(o) && <Button size="sm" onClick={() => run(() => m.refresh.mutateAsync(o.id), "Status refreshed")} loading={m.refresh.isPending} disabled={!keyConfigured || !o.submissionId}>Refresh status</Button>}
          {!sent(o) && <Button size="sm" variant="ghost" onClick={() => { setErr(null); setConfirm("delete"); }}>Delete</Button>}
          {o.state === "prepared" && !sent(o) && !permission.canPlaceOrder && (
            <span id={`whcc-restricted-${o.id}`} className="text-xs text-stone-500">Placing orders is restricted for your account; you can still edit it.</span>
          )}
        </div>
      )}
      {!confirm && err ? <InlineError error={err} /> : null}

      <ConfirmDialog open={confirm === "submit"} title="Place this order with WHCC?" confirmLabel="Place order" danger={false} loading={m.submit.isPending}
        onClose={() => setConfirm(null)} onConfirm={() => run(() => m.submit.mutateAsync(o.id), "Order sent to WHCC")} error={err ? <InlineError error={err} /> : null}>
        <p>
          This sends {o.quantity} × {o.catalogSnapshot.sizeLabel} album{o.quantity > 1 ? "s" : ""} to WHCC for printing on {accountName}
          {total ? <> for <strong>{money(total.total ?? total)}</strong></> : null}, shipped to {r.name} in {r.city}.
        </p>
        <p className="text-xs text-stone-500">This uses WHCC's test host. If the connection drops, placing it again is safe: WHCC recognises the repeat and won't print twice.</p>
      </ConfirmDialog>
      <ConfirmDialog open={confirm === "delete"} title="Delete this staged order?" loading={m.remove.isPending} onClose={() => setConfirm(null)}
        onConfirm={() => run(() => m.remove.mutateAsync(o.id), "Order deleted")} error={err ? <InlineError error={err} /> : null}>
        <p>The album itself is kept.</p>
      </ConfirmDialog>
    </Card>
  );
}

function OrderForm({ open, order, albumId, shippingOptions, onClose }: {
  open: boolean; order?: OrderPrep; albumId: number; shippingOptions: { id: string; priority: string; label: string; price?: { value: string | number; code?: string } }[]; onClose: () => void;
}) {
  const toast = useToast();
  const m = useOrderMutations();
  const [f, setF] = useState<OrderInput>({ quantity: 1, recipient: emptyAddress, shippingPriority: "", instructions: "", reference: "" });
  const [err, setErr] = useState<unknown>(null);
  useEffect(() => {
    if (!open) return;
    setErr(null);
    setF(order ? { quantity: order.quantity, recipient: { ...emptyAddress, ...order.recipient }, shippingPriority: order.shippingPriority, instructions: order.instructions, reference: order.reference }
      : { quantity: 1, recipient: { ...emptyAddress }, shippingPriority: "", instructions: "", reference: "" });
  }, [open, order]);
  const fields = err instanceof ApiError ? err.fields : {};
  const fe = (k: string) => fields[`recipient.${k}`] ?? fields[k];
  const addr = (k: keyof OrderInput["recipient"], v: string) => setF((x) => ({ ...x, recipient: { ...x.recipient, [k]: v } }));
  const saving = m.create.isPending || m.update.isPending;
  const save = async () => {
    setErr(null);
    try {
      if (order) await m.update.mutateAsync({ id: order.id, input: f });
      else await m.create.mutateAsync({ albumId, input: f });
      toast(order ? "Order saved — check it again before placing" : "Order staged");
      onClose();
    } catch (e) { setErr(e); }
  };

  return (
    <Modal open={open} onClose={onClose} title={order ? `Edit order #${order.id}` : "Stage an order"}
      footer={<><Button onClick={onClose} disabled={saving}>Cancel</Button><Button variant="primary" onClick={save} loading={saving}>{order ? "Save order" : "Stage order"}</Button></>}>
      <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); save(); }}>
        <TextInput label="Quantity" type="number" min={1} max={100} value={f.quantity} error={fields.quantity} onChange={(e) => setF({ ...f, quantity: Number(e.target.value) || 1 })} />
        <fieldset className="space-y-3">
          <legend className="text-sm font-medium text-stone-700 dark:text-stone-300">Ship to</legend>
          <TextInput label="Name" value={f.recipient.name} error={fe("name")} autoComplete="name" onChange={(e) => addr("name", e.target.value)} />
          <TextInput label="Street address" value={f.recipient.addr1} error={fe("addr1")} autoComplete="address-line1" onChange={(e) => addr("addr1", e.target.value)} />
          <TextInput label="Apartment, suite (optional)" value={f.recipient.addr2 ?? ""} autoComplete="address-line2" onChange={(e) => addr("addr2", e.target.value)} />
          <div className="grid gap-3 sm:grid-cols-3">
            <TextInput label="City" value={f.recipient.city} error={fe("city")} autoComplete="address-level2" onChange={(e) => addr("city", e.target.value)} />
            <TextInput label="State" value={f.recipient.state} error={fe("state")} autoComplete="address-level1" onChange={(e) => addr("state", e.target.value)} />
            <TextInput label="ZIP" value={f.recipient.zip} error={fe("zip")} autoComplete="postal-code" onChange={(e) => addr("zip", e.target.value)} />
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <TextInput label="Country" value={f.recipient.country} maxLength={2} error={fe("country")} hint="Two-letter code, e.g. US" onChange={(e) => addr("country", e.target.value.toUpperCase())} />
            <TextInput label="Phone (optional)" type="tel" value={f.recipient.phone ?? ""} autoComplete="tel" onChange={(e) => addr("phone", e.target.value)} />
          </div>
        </fieldset>
        <Field label="Shipping" htmlFor="whcc-ship" error={fields.shippingPriority} hint={shippingOptions.length ? undefined : "Shipping choices appear after the order is checked with WHCC."}>
          <select id="whcc-ship" className={inputClass} value={f.shippingPriority} onChange={(e) => setF({ ...f, shippingPriority: e.target.value })}>
            <option value="">{shippingOptions.length ? "Choose shipping…" : "Not chosen yet"}</option>
            {shippingOptions.map((s) => <option key={s.id} value={s.priority}>{s.label}{s.price ? ` — ${money(s.price)}` : ""}</option>)}
            {f.shippingPriority && !shippingOptions.some((s) => s.priority === f.shippingPriority) && <option value={f.shippingPriority}>{f.shippingPriority}</option>}
          </select>
        </Field>
        <TextInput label="Reference (optional)" maxLength={32} value={f.reference} error={fields.reference} hint="Shown on the WHCC order, up to 32 characters." onChange={(e) => setF({ ...f, reference: e.target.value })} />
        <TextArea label="Instructions for WHCC (optional)" rows={2} maxLength={1000} value={f.instructions} error={fields.instructions} onChange={(e) => setF({ ...f, instructions: e.target.value })} />
        {err && !Object.keys(fields).length ? <InlineError error={err} /> : null}
      </form>
    </Modal>
  );
}
