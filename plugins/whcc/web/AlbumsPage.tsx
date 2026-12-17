import { useEffect, useState, type ReactNode } from "react";
import { Link, useLocation, useNavigate, useSearchParams } from "react-router-dom";
import { useAuth } from "@/app/auth";
import { PageContainer } from "@/app/Layout";
import { Button } from "@/components/ui/Button";
import { ConfirmDialog } from "@/components/ui/Modal";
import { Badge, Card, PageHeader, Tabs } from "@/components/ui/Page";
import { EmptyState, ErrorState, InlineError, LoadingState } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { formatDateTime } from "@/lib/dates";
import { useQueryClient } from "@tanstack/react-query";
import { useAlbum, useAlbumDetails, useAlbumMutations, useAlbums, useWhccStatus, type Album, type WhccStatus } from "./api";
import { AlbumForm } from "./AlbumForm";
import { EDITOR_STATE, money, sizeLabel, WHCC_ITEM_STATUS } from "./model";
import { OrdersPanel } from "./OrdersPanel";
import { NotConfiguredNotice, Notice } from "./shared";

const ROOT = "/x/whcc/albums";

/** /x/whcc/albums lists albums; /x/whcc/albums/:id shows one. */
export function AlbumsPage() {
  const loc = useLocation();
  const status = useWhccStatus();
  const id = Number(loc.pathname.slice(ROOT.length).replace(/^\/|\/$/g, ""));
  return (
    <PageContainer>
      {status.isPending ? <LoadingState /> : status.isError ? <ErrorState error={status.error} onRetry={() => status.refetch()} /> : id > 0 ? <AlbumDetail id={id} status={status.data} /> : <AlbumList status={status.data} />}
    </PageContainer>
  );
}

function AlbumList({ status }: { status: WhccStatus }) {
  const { canEdit } = useAuth();
  const [params, setParams] = useSearchParams();
  const showArchived = params.get("view") === "archived";
  const albums = useAlbums(showArchived);
  const nav = useNavigate();
  const [creating, setCreating] = useState(false);
  return (
    <>
      <PageHeader title="Print albums" subtitle="Design family photo albums and stage them as orders with WHCC."
        actions={canEdit && <Button variant="primary" onClick={() => setCreating(true)}>+ New album</Button>} />
      <div className="mb-4"><NotConfiguredNotice status={status} /></div>
      <div className="mb-4">
        <Tabs tabs={[{ id: "active", label: "Albums" }, { id: "archived", label: "Archived" }]} value={showArchived ? "archived" : "active"}
          onChange={(v) => setParams(v === "archived" ? { view: "archived" } : {}, { replace: true })} />
      </div>
      {albums.isPending ? <LoadingState label="Loading albums…" /> : albums.isError ? <ErrorState error={albums.error} onRetry={() => albums.refetch()} /> : albums.data.length === 0 ? (
        showArchived ? <EmptyState icon="❒" title="No archived albums">Archive an album to tidy it away while keeping it and its orders.</EmptyState> : <EmptyState icon="❒" title="No albums yet" action={canEdit && <Button variant="primary" onClick={() => setCreating(true)}>Start an album</Button>}>
          Pick a size and cover, choose photos, then lay the pages out in WHCC's editor.
        </EmptyState>
      ) : (
        <ul className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          {albums.data.map((a) => {
            const ed = EDITOR_STATE[a.editorState];
            return (
              <li key={a.id}>
                <Link to={`${ROOT}/${a.id}`} className="block h-full rounded-xl bg-white p-4 shadow-sm ring-1 ring-stone-200 hover:ring-brand-400 focus-visible:ring-2 focus-visible:ring-brand-500 dark:bg-stone-900 dark:ring-stone-800">
                  <div className="font-medium">{a.title}</div>
                  <div className="mt-1 text-sm text-stone-500">{sizeLabel(a.size)} album</div>
                  <div className="mt-2 flex flex-wrap gap-1.5"><Badge tone={ed.tone}>{ed.label}</Badge><Badge>{a.photoMediaIds.length} photos</Badge></div>
                </Link>
              </li>
            );
          })}
        </ul>
      )}
      <AlbumForm open={creating} onClose={() => setCreating(false)} onSaved={(a) => nav(`${ROOT}/${a.id}`)} />
    </>
  );
}

const EDITOR_RETURN: Record<string, { tone: "stone" | "amber" | "red"; text: string }> = {
  finished: { tone: "stone", text: "Welcome back — the album design is finished. Stage or re-check an order below." },
  cancelled: { tone: "amber", text: "You left WHCC's editor without finishing. Your work there is kept; open the editor again to finish." },
  invalid: { tone: "red", text: "That editor link had already been used or didn't match this album. Open the editor again from here." },
};

function AlbumDetail({ id, status }: { id: number; status: WhccStatus }) {
  const { canEdit } = useAuth();
  const album = useAlbum(id);
  const { editorLink, remove, startOver, archive } = useAlbumMutations();
  const qc = useQueryClient();
  const toast = useToast();
  const nav = useNavigate();
  const [params, setParams] = useSearchParams();
  const [editing, setEditing] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [restarting, setRestarting] = useState(false);
  const [err, setErr] = useState<unknown>(null);
  const [returned] = useState(() => params.get("editor") ?? "");
  useEffect(() => {
    // Back from WHCC's editor: re-read what WHCC now reports.
    if (returned) qc.invalidateQueries({ queryKey: ["whcc", "details", id] });
  }, [returned, id, qc]);
  useEffect(() => {
    if (params.has("editor")) setParams((p) => { const n = new URLSearchParams(p); n.delete("editor"); return n; }, { replace: true });
  }, [params, setParams]);

  if (album.isPending) return <LoadingState label="Loading album…" />;
  if (album.isError) return <ErrorState error={album.error} onRetry={() => album.refetch()} title="Couldn't load this album" />;
  const a = album.data;
  const ed = EDITOR_STATE[a.editorState];
  const archived = !!a.archivedAt;
  const editable = canEdit && !archived; // archived albums are read-only
  const canDesign = editable && status.keyConfigured && !!status.publicBaseUrl;
  const setArchived = async (v: boolean) => {
    setErr(null);
    try { await archive.mutateAsync({ id: a.id, archived: v }); toast(v ? "Album archived" : "Album restored"); if (v) nav(ROOT); } catch (e) { setErr(e); }
  };

  const openEditor = async () => {
    setErr(null);
    // Open the tab first (inside the click) so popup blockers allow it, then point it at WHCC.
    const w = window.open("about:blank", "_blank");
    try {
      const { url } = await editorLink.mutateAsync(a.id);
      if (w) { w.opener = null; w.location.href = url; } else window.location.href = url;
    } catch (e) {
      w?.close();
      setErr(e);
    }
  };

  return (
    <>
      <nav className="mb-2 text-sm"><Link to={ROOT} className="text-brand-700 hover:underline dark:text-brand-300">← Print albums</Link></nav>
      <PageHeader title={a.title} subtitle={<>{sizeLabel(a.size)} album</>}
        actions={canEdit && (archived ? (
          <Button onClick={() => setArchived(false)} loading={archive.isPending}>Unarchive</Button>
        ) : (
          <><Button onClick={() => setEditing(true)}>Edit album</Button>
            <Button variant="ghost" onClick={() => setArchived(true)} loading={archive.isPending}>Archive</Button>
            <Button variant="ghost" onClick={() => { setErr(null); setDeleting(true); }}>Delete</Button></>
        ))} />
      <div className="space-y-6">
        {archived && (
          <Notice tone="stone" title="This album is archived">
            It's kept with its orders but can't be changed. Order status still updates.{canEdit && " Unarchive it to edit, design or order again."}
          </Notice>
        )}
        {EDITOR_RETURN[returned] && <Notice tone={EDITOR_RETURN[returned].tone}>{EDITOR_RETURN[returned].text}</Notice>}
        <NotConfiguredNotice status={status} />
        <Card className="space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="text-lg font-semibold">Design</h2>
              <Badge tone={ed.tone}>{ed.label}</Badge>
            </div>
            {editable && (
              <Button variant={a.editorState === "finished" ? "secondary" : "primary"} onClick={openEditor} loading={editorLink.isPending} disabled={!canDesign}>
                {a.editorState === "not_started" ? "Design in WHCC editor ↗" : "Open WHCC editor ↗"}
              </Button>
            )}
          </div>
          <p className="text-sm text-stone-600 dark:text-stone-300">
            Pages are laid out in WHCC's Album Editor, which opens in a new tab and brings you back here when you finish.
            {a.editorState === "finished" && " Opening it again un-finishes the design until you finish it again."}
          </p>
          {editable && status.keyConfigured && !status.publicBaseUrl && (
            <Notice>WHCC's editor needs this site's public https address. An administrator can set it in Settings → WHCC printing.</Notice>
          )}
          {err && !deleting && !restarting ? <InlineError error={err} /> : null}
          <dl className="grid gap-x-6 gap-y-1 text-sm sm:grid-cols-2">
            <div><dt className="inline text-stone-500">Photos: </dt><dd className="inline">{a.configuredProductId ? `${a.sentPhotoMediaIds.length} sent to WHCC` : `${a.photoMediaIds.length} chosen`}</dd></div>
            {a.editorFinishedAt && <div><dt className="inline text-stone-500">Finished: </dt><dd className="inline">{formatDateTime(a.editorFinishedAt)}</dd></div>}
            <div><dt className="inline text-stone-500">Updated: </dt><dd className="inline">{formatDateTime(a.updatedAt)}</dd></div>
          </dl>
          {a.notes && <p className="whitespace-pre-wrap text-sm">{a.notes}</p>}
          {a.configuredProductId && status.keyConfigured && <WhccDetails album={a} />}
          {editable && a.configuredProductId && (
            <div className="border-t border-stone-100 pt-3 text-sm dark:border-stone-800">
              <Button size="sm" variant="ghost" onClick={() => { setErr(null); setRestarting(true); }}>Start over at WHCC…</Button>
              <span className="ml-2 text-xs text-stone-500">Sends the album's current photos to a new, blank WHCC album.</span>
            </div>
          )}
        </Card>
        <OrdersPanel album={a} canEdit={editable} permission={status.permission} keyConfigured={status.keyConfigured} accountName={status.accountName} />
      </div>
      <AlbumForm open={editing} onClose={() => setEditing(false)} album={a} />
      <ConfirmDialog open={restarting} title="Start this album over at WHCC?" confirmLabel="Start over" loading={startOver.isPending} onClose={() => setRestarting(false)}
        error={err ? <InlineError error={err} /> : null}
        onConfirm={async () => { setErr(null); try { await startOver.mutateAsync(a.id); setRestarting(false); toast("Album started over — choose photos, then design it again"); } catch (e) { setErr(e); } }}>
        <p>WHCC can't add photos to an album it already has. Starting over lets you change the photos and size, and the next <strong>Design in WHCC editor</strong> creates a new, blank album at WHCC with them.</p>
        <p><strong>Pages already laid out in WHCC's editor are not carried over.</strong> Staged orders go back to draft and need checking again.</p>
      </ConfirmDialog>
      <ConfirmDialog open={deleting} title="Delete this album?" loading={remove.isPending} onClose={() => setDeleting(false)} error={err ? <InlineError error={err} /> : null}
        onConfirm={async () => { setErr(null); try { await remove.mutateAsync(a.id); toast("Album deleted"); nav(ROOT); } catch (e) { setErr(e); } }}>
        <p>Its staged orders are deleted too. Albums with an order already sent to WHCC can't be deleted; archive them instead.</p>
      </ConfirmDialog>
    </>
  );
}

/** "Order details": what WHCC reports for the album's item. */
function WhccDetails({ album }: { album: Album }) {
  const d = useAlbumDetails(album.id, true);
  const st = d.data ? (d.data.status === "ready" || d.data.validForOrder ? WHCC_ITEM_STATUS.ready : WHCC_ITEM_STATUS[d.data.status] ?? { label: d.data.status, tone: "stone" as const }) : null;
  const row = (k: string, v: ReactNode) => <div key={k}><dt className="inline text-stone-500">{k}: </dt><dd className="inline">{v}</dd></div>;
  return (
    <section aria-labelledby="whcc-details" className="space-y-2 border-t border-stone-100 pt-3 dark:border-stone-800">
      <div className="flex flex-wrap items-center gap-2">
        <h3 id="whcc-details" className="font-medium">Order details from WHCC</h3>
        {st && <Badge tone={st.tone}>{st.label}</Badge>}
        <Button size="sm" variant="ghost" onClick={() => d.refetch()} loading={d.isFetching}>Refresh</Button>
      </div>
      {d.isPending ? <p className="text-sm text-stone-500">Asking WHCC…</p> : d.isError ? <InlineError error={d.error} /> : (
        <>
          <dl className="grid gap-x-6 gap-y-1 text-sm sm:grid-cols-2">
            {d.data.productName && row("Product", d.data.productName)}
            {d.data.unitPrice && row("Price per album", <>{money(d.data.unitPrice)} <span className="text-xs text-stone-500">(before shipping and tax)</span></>)}
            {row("Ready to order", d.data.validForOrder ? "Yes" : "Not yet")}
          </dl>
          {d.data.issues.length > 0 && !d.data.validForOrder && (
            <ul className="list-disc pl-5 text-xs text-stone-500">{d.data.issues.map((i) => <li key={i.message}>{i.message}</li>)}</ul>
          )}
          {d.data.selections.length > 0 && (
            <details className="text-sm">
              <summary className="cursor-pointer text-stone-600 dark:text-stone-300">Choices when the album was created at WHCC</summary>
              <dl className="mt-1 grid gap-x-6 gap-y-1 sm:grid-cols-2">
                {d.data.selections.map((x) => row(x.name, x.value || "—"))}
                {d.data.createdPrice && row("Price then", money(d.data.createdPrice))}
              </dl>
              <p className="mt-1 text-xs text-stone-500">Changes made in WHCC's editor (cover, spreads and so on) are reflected in the price above but aren't listed here: WHCC doesn't report them back.</p>
            </details>
          )}
          <p className="text-xs text-stone-500">
            Checked {formatDateTime(d.data.checkedAt)}
            {d.data.proofUrl && <> · <a href={d.data.proofUrl} target="_blank" rel="noopener noreferrer" className="text-brand-700 hover:underline dark:text-brand-300">View WHCC proof ↗</a></>}
          </p>
        </>
      )}
    </section>
  );
}
