import { useEffect, useState } from "react";
import { useMediaList, useSetPortrait } from "@/api/hooks";
import type { Media, Person } from "@/api/types";
import { Button } from "@/components/ui/Button";
import { inputClass } from "@/components/ui/Field";
import { Modal } from "@/components/ui/Modal";
import { EmptyState, ErrorState, InlineError, LoadingState } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { linkedLabel, personName } from "@/lib/format";
import { MediaThumb } from "./MediaGrid";

/** Pick an already-uploaded image as a person's profile photo. */
export function MediaPickerModal({ person, onClose }: { person: Person; onClose: () => void }) {
  const name = personName(person);
  const [scope, setScope] = useState<"linked" | "all">("linked");
  const [q, setQ] = useState("");
  const [query, setQuery] = useState("");
  useEffect(() => { const t = setTimeout(() => setQuery(q.trim()), 250); return () => clearTimeout(t); }, [q]);
  const linked = useMediaList({ personId: person.id, type: "image", q: query || undefined, limit: 120 });
  const all = useMediaList({ type: "image", q: query || undefined, limit: 120 }, scope === "all");
  // Start on "All photos" when nothing is linked to this person yet.
  const [scopeChosen, setScopeChosen] = useState(false);
  useEffect(() => {
    if (!scopeChosen && !query && linked.data && linked.data.total === 0) setScope("all");
  }, [linked.data, query, scopeChosen]);
  const list = scope === "linked" ? linked : all;
  const [picked, setPicked] = useState<Media | null>(null);
  const setPortrait = useSetPortrait();
  const toast = useToast();

  const save = async () => {
    if (!picked) return;
    try {
      await setPortrait.mutateAsync({ personId: person.id, mediaId: picked.id });
      toast(`Profile photo updated for ${name}`);
      onClose();
    } catch { /* shown inline */ }
  };

  return (
    <Modal open onClose={onClose} title="Select from Uploaded Media" size="lg"
      footer={<>
        <Button onClick={onClose} disabled={setPortrait.isPending}>Cancel</Button>
        <Button variant="primary" onClick={save} disabled={!picked} loading={setPortrait.isPending}>Use as profile photo</Button>
      </>}>
      <div className="space-y-3">
        <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
          <div className="flex gap-1 rounded-lg bg-stone-100 p-1 text-sm dark:bg-stone-800" role="radiogroup" aria-label="Which photos">
            {(["linked", "all"] as const).map((s) => (
              <button key={s} type="button" role="radio" aria-checked={scope === s} onClick={() => { setScope(s); setScopeChosen(true); }}
                className={`whitespace-nowrap rounded-md px-3 py-1.5 font-medium ${scope === s ? "bg-white shadow-sm dark:bg-stone-900" : "text-stone-500"}`}>
                {s === "linked" ? `Linked to ${person.givenName || name}` : "All photos"}
              </button>
            ))}
          </div>
          <input type="search" aria-label="Search photos" placeholder="Search by title or person…" value={q} onChange={(e) => setQ(e.target.value)} className={`${inputClass} sm:flex-1`} />
        </div>
        {list.isPending ? (
          <LoadingState className="py-10" />
        ) : list.isError ? (
          <ErrorState error={list.error} onRetry={() => list.refetch()} />
        ) : list.data.items.length === 0 ? (
          <EmptyState icon="▣" title={query ? "No photos match" : scope === "linked" ? `No photos linked to ${name}` : "No photos uploaded yet"}>
            {scope === "linked" && !query ? "Try “All photos”, or upload one in the Media tab." : "Upload images in Media to use them as profile photos."}
          </EmptyState>
        ) : (
          <ul className="grid max-h-[55vh] grid-cols-2 gap-3 overflow-y-auto p-1 sm:grid-cols-3 md:grid-cols-4" aria-label="Photos">
            {list.data.items.map((m) => {
              const isPicked = picked?.id === m.id;
              const isCurrent = person.portraitMediaId === m.id;
              return (
                <li key={m.id}>
                  <button type="button" aria-pressed={isPicked} onClick={() => setPicked(m)} onDoubleClick={() => { setPicked(m); }}
                    className={`group block w-full overflow-hidden rounded-xl bg-white text-left shadow-sm ring-2 dark:bg-stone-900 ${
                      isPicked ? "ring-brand-600" : "ring-transparent hover:ring-brand-300 dark:hover:ring-brand-700"}`}>
                    <div className="relative aspect-square overflow-hidden ring-1 ring-inset ring-stone-200 dark:ring-stone-800">
                      <MediaThumb m={m} />
                      {isCurrent && <span className="absolute left-1.5 top-1.5 rounded-full bg-stone-900/75 px-2 py-0.5 text-[10px] font-medium text-white">Current</span>}
                      {isPicked && <span aria-hidden="true" className="absolute right-1.5 top-1.5 flex h-6 w-6 items-center justify-center rounded-full bg-brand-600 text-xs text-white">✓</span>}
                    </div>
                    <div className="p-2">
                      <div className="truncate text-sm font-medium">{m.title || m.originalName}</div>
                      <div className="truncate text-xs text-stone-500" title={m.people.map((p) => p.name).join(", ") || undefined}>{linkedLabel(m.people)}</div>
                    </div>
                  </button>
                </li>
              );
            })}
          </ul>
        )}
        {list.data && list.data.total > list.data.items.length && (
          <p className="text-xs text-stone-500">Showing {list.data.items.length} of {list.data.total}. Search to narrow it down.</p>
        )}
        <InlineError error={setPortrait.error} />
      </div>
    </Modal>
  );
}
