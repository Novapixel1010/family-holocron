import { useEffect, useState } from "react";
import { ApiError } from "@/api/client";
import { TextInput } from "@/components/ui/Field";
import { useAuth } from "@/app/auth";
import { Button } from "@/components/ui/Button";
import { Badge, Card } from "@/components/ui/Page";
import { ErrorState, errorMessage, InlineError, LoadingState } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { userLabel } from "@/lib/format";
import { useRestrictions, useSaveWhccSettings, useSetRestriction, useSubscription, useSubscriptionMutations, useWhccSettings, useWhccStatus, type WhccStatus } from "./api";
import { Notice, StatusDot } from "./shared";

/** Settings → WHCC printing (admins only; the server enforces it too). */
export function WhccSettings() {
  const status = useWhccStatus();
  return (
    <div className="space-y-6">
      {status.isPending ? <Card><LoadingState /></Card> : status.isError ? <Card><ErrorState error={status.error} onRetry={() => status.refetch()} /></Card> : (
        <>
          <ConfigCard s={status.data} />
          <AccountNameCard />
          <AddressCard />
          <RestrictionsCard />
          <EventsCard s={status.data} />
        </>
      )}
    </div>
  );
}

function ConfigCard({ s }: { s: WhccStatus }) {
  return (
    <Card>
      <h2 className="font-semibold">WHCC connection</h2>
      <p className="mb-4 mt-1 text-sm text-stone-500">Secrets are set on the server as environment variables (or in its <code className="font-mono text-xs">.env</code> file), so they stay out of the database and its backups. Their values are never shown here.</p>
      <div className="space-y-2">
        <StatusDot ok={s.keyConfigured && !s.stopped}>
          API key <code className="font-mono text-xs">{s.keyEnv}</code>: {s.stopped ? <strong>rejected by WHCC — calls stopped</strong> : s.keyConfigured ? "present" : "missing"}
        </StatusDot>
        <StatusDot ok>Host: WHCC test host <code className="font-mono text-xs">{s.testHost}</code> (orders are never sent to the live host)</StatusDot>
        <StatusDot ok={s.webhookSecretSet}>
          Event signing secret <code className="font-mono text-xs">{s.webhookSecretEnv}</code>: {s.webhookSecretSet ? "present" : "missing (order status events are refused)"}
        </StatusDot>
        <StatusDot ok>API call notes: <code className="font-mono text-xs break-all">{s.notesFile}</code> (method, path, status and IDs only)</StatusDot>
      </div>
      {s.stopped && <div className="mt-3"><Notice tone="red">{s.stopped}</Notice></div>}
    </Card>
  );
}

function AccountNameCard() {
  const settings = useWhccSettings();
  const save = useSaveWhccSettings();
  const toast = useToast();
  const [value, setValue] = useState("");
  const [err, setErr] = useState<unknown>(null);
  useEffect(() => { if (settings.data) setValue(settings.data.accountNameIsDefault ? "" : settings.data.accountName); }, [settings.data]);
  const fieldErr = err instanceof ApiError ? err.fields.accountName : undefined;
  const current = settings.data ? (settings.data.accountNameIsDefault ? "" : settings.data.accountName) : "";
  return (
    <Card>
      <h2 className="font-semibold">Account name</h2>
      <p className="mb-4 mt-1 text-sm text-stone-500">
        What to call the WHCC account orders are placed on, e.g. “Mom's account” or “the studio's business account”. Everyone sees it on albums and when placing an order.
        This is only a label: the account itself is the one the API key belongs to.
      </p>
      {settings.isPending ? <LoadingState /> : settings.isError ? <ErrorState error={settings.error} onRetry={() => settings.refetch()} /> : (
        <form className="flex flex-col gap-2 sm:flex-row sm:items-start" onSubmit={async (e) => {
          e.preventDefault();
          setErr(null);
          try { await save.mutateAsync({ accountName: value }); toast(value.trim() ? "Account name saved" : "Account name reset"); } catch (x) { setErr(x); }
        }}>
          <div className="flex-1">
            <TextInput label="Account name" maxLength={60} placeholder={settings.data.accountNameIsDefault ? settings.data.accountName : "the family's WHCC account"} value={value} error={fieldErr}
              hint={<>Shown as “placed on <strong>{value.trim() || settings.data.accountName}</strong>”. Leave empty for the default.</>} onChange={(e) => setValue(e.target.value)} />
          </div>
          <Button type="submit" variant="primary" className="sm:mt-6" loading={save.isPending} disabled={value.trim().replace(/\s+/g, " ") === current}>Save</Button>
        </form>
      )}
      {err && !fieldErr ? <div className="mt-2"><InlineError error={err} /></div> : null}
    </Card>
  );
}

function AddressCard() {
  const settings = useWhccSettings();
  const save = useSaveWhccSettings();
  const toast = useToast();
  const [value, setValue] = useState("");
  const [err, setErr] = useState<unknown>(null);
  useEffect(() => { if (settings.data) setValue(settings.data.publicBaseUrl); }, [settings.data]);
  const fieldErr = err instanceof ApiError ? err.fields.publicBaseUrl : undefined;
  return (
    <Card>
      <h2 className="font-semibold">Public address</h2>
      <p className="mb-4 mt-1 text-sm text-stone-500">
        This server's address on the internet, starting with https://. WHCC's editor sends people back to it, WHCC fetches album photos from it,
        and order status events are delivered to it.
      </p>
      {settings.isPending ? <LoadingState /> : settings.isError ? <ErrorState error={settings.error} onRetry={() => settings.refetch()} /> : settings.data.publicUrlFromEnv ? (
        <StatusDot ok>
          <code className="font-mono text-xs break-all">{settings.data.publicBaseUrl}</code> — set by <code className="font-mono text-xs">{settings.data.publicUrlEnv}</code> on the server. Change or remove it there to edit it here.
        </StatusDot>
      ) : (
        <form className="flex flex-col gap-2 sm:flex-row sm:items-start" onSubmit={async (e) => {
          e.preventDefault();
          setErr(null);
          try { await save.mutateAsync({ publicBaseUrl: value }); toast(value.trim() ? "Public address saved" : "Public address cleared"); } catch (x) { setErr(x); }
        }}>
          <div className="flex-1">
            <TextInput label="Public https address" type="url" inputMode="url" placeholder="https://family.example.com" value={value} error={fieldErr}
              hint="Leave empty to turn off WHCC's editor, photo links and order events." onChange={(e) => setValue(e.target.value)} />
          </div>
          <Button type="submit" variant="primary" className="sm:mt-6" loading={save.isPending} disabled={value.trim().replace(/\/$/, "") === settings.data.publicBaseUrl}>Save</Button>
        </form>
      )}
      {err && !fieldErr ? <div className="mt-2"><InlineError error={err} /></div> : null}
    </Card>
  );
}

function RestrictionsCard() {
  const { user } = useAuth();
  const rows = useRestrictions();
  const set = useSetRestriction();
  const toast = useToast();
  const [busy, setBusy] = useState<number | null>(null);
  return (
    <Card>
      <h2 className="font-semibold">Who can place orders</h2>
      <p className="mb-4 mt-1 text-sm text-stone-500">
        Turn ordering off for anyone who should design albums but not send them to WHCC. <strong>Restricted people keep full view and edit access</strong> to
        albums and staged orders; only the final “Place order” step is blocked, in the app and in the API. Viewers can never place orders.
      </p>
      {rows.isPending ? <LoadingState /> : rows.isError ? <ErrorState error={rows.error} onRetry={() => rows.refetch()} /> : (
        <ul className="divide-y divide-stone-200 dark:divide-stone-800">
          {rows.data.map((r) => {
            const id = `whcc-can-order-${r.user.id}`;
            return (
              <li key={r.user.id} className="flex flex-wrap items-center gap-3 py-3">
                <div className="min-w-0 flex-1">
                  <div className="font-medium">{userLabel(r.user)} {r.user.id === user?.id && <span className="text-xs text-stone-500">(you)</span>}</div>
                  <div className="mt-0.5 flex flex-wrap gap-1.5">
                    <Badge>{r.role}</Badge>
                    {r.status !== "active" && <Badge tone="amber">{r.status}</Badge>}
                    {r.restricted && <Badge tone="amber">ordering restricted · can still view &amp; edit</Badge>}
                  </div>
                </div>
                {r.role === "viewer" ? (
                  <span className="text-sm text-stone-500">View only</span>
                ) : (
                  <label htmlFor={id} className="flex items-center gap-2 text-sm">
                    <input id={id} type="checkbox" className="h-4 w-4 rounded" checked={!r.restricted} disabled={busy === r.user.id}
                      onChange={async (e) => {
                        setBusy(r.user.id);
                        try {
                          await set.mutateAsync({ userId: r.user.id, canPlaceOrder: e.target.checked });
                          toast(e.target.checked ? `${userLabel(r.user)} can place orders` : `${userLabel(r.user)} can no longer place orders (still can view and edit)`);
                        } catch (err) {
                          toast(errorMessage(err), "error");
                        } finally {
                          setBusy(null);
                        }
                      }} />
                    Can place orders
                  </label>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </Card>
  );
}

function EventsCard({ s }: { s: WhccStatus }) {
  const ready = s.keyConfigured && !s.stopped && !!s.publicBaseUrl && s.webhookSecretSet;
  const sub = useSubscription(ready);
  const { ensure, test } = useSubscriptionMutations();
  const toast = useToast();
  const mine = sub.data?.subscriptions.find((x) => x.forThisApp);
  return (
    <Card>
      <h2 className="font-semibold">Order status events</h2>
      <p className="mb-4 mt-1 text-sm text-stone-500">
        WHCC tells this app when an order is accepted, rejected, shipped or cancelled. One subscription serves the whole account and is reused; it's never made per order.
      </p>
      {!ready ? (
        <Notice tone="stone">
          Needs the API key, the public address and <code className="font-mono">{s.webhookSecretEnv}</code>. That secret is one you make up (32–255 characters, no spaces, e.g. from <code className="font-mono">openssl rand -base64 48</code>); this button then registers it with WHCC.
          Until then use “Refresh status” on an order.
        </Notice>
      ) : sub.isPending ? <LoadingState /> : sub.isError ? <InlineError error={sub.error} /> : (
        <div className="space-y-3 text-sm">
          <p>Callback: <code className="font-mono text-xs break-all">{sub.data.callbackUri}</code></p>
          {mine ? (
            <p className="flex flex-wrap items-center gap-2">Subscription <code className="font-mono text-xs">{mine.id}</code> <Badge tone={mine.status === "enabled" ? "brand" : "amber"}>{mine.status}</Badge> {!mine.reusable && <Badge tone="amber">needs updating</Badge>}</p>
          ) : (
            <p className="text-stone-500">No subscription points at this app yet ({sub.data.subscriptions.length} on the account).</p>
          )}
          {sub.data.notes?.map((n) => <p key={n} className="text-xs text-stone-500">{n}</p>)}
          <div className="flex flex-wrap gap-2">
            <Button size="sm" onClick={async () => { try { const r = await ensure.mutateAsync(); toast(r.created ? "Subscription created" : "Existing subscription reused"); } catch (e) { toast(errorMessage(e), "error"); } }} loading={ensure.isPending}>
              {mine?.reusable ? "Check subscription" : "Set up subscription"}
            </Button>
            {mine?.reusable && (
              <Button size="sm" variant="ghost" onClick={async () => { try { await test.mutateAsync(); toast("Test event requested"); } catch (e) { toast(errorMessage(e), "error"); } }} loading={test.isPending}>Send test event</Button>
            )}
          </div>
        </div>
      )}
    </Card>
  );
}
