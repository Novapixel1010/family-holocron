import { useEffect, useState } from "react";
import { ApiError } from "@/api/client";
import { useMediaList } from "@/api/hooks";
import { Button } from "@/components/ui/Button";
import { Field, TextArea, TextInput } from "@/components/ui/Field";
import { Modal } from "@/components/ui/Modal";
import { InlineError, Spinner } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { MediaThumb } from "@/features/media/MediaGrid";
import { useAlbumMutations, type Album, type AlbumInput, type SizeKey } from "./api";
import { SIZES } from "./model";

// Cover, paper and other choices are made in WHCC's editor. coverTemplate and
// options stay in the API, and an existing album's values are passed through unchanged.
const blank: AlbumInput = { title: "", size: "10x10", coverTemplate: "", options: {}, photoMediaIds: [], notes: "" };

export function AlbumForm({ open, onClose, album, onSaved }: { open: boolean; onClose: () => void; album?: Album; onSaved?: (a: Album) => void }) {
  const toast = useToast();
  const { create, update } = useAlbumMutations();
  const photos = useMediaList({ type: "image", limit: 200 }, open);
  const [form, setForm] = useState<AlbumInput>(blank);
  const [err, setErr] = useState<unknown>(null);
  // Once WHCC has the album, its size and photos are fixed there: WHCC's API
  // can't add photos to an existing album.
  const atWhcc = !!album?.configuredProductId;

  useEffect(() => {
    if (!open) return;
    setErr(null);
    setForm(album ? { title: album.title, size: album.size, coverTemplate: album.coverTemplate, options: { ...album.options }, photoMediaIds: [...album.photoMediaIds], notes: album.notes } : blank);
  }, [open, album]);

  const fields = err instanceof ApiError ? err.fields : {};
  const saving = create.isPending || update.isPending;
  const set = <K extends keyof AlbumInput>(k: K, v: AlbumInput[K]) => setForm((f) => ({ ...f, [k]: v }));
  const togglePhoto = (id: number) => set("photoMediaIds", form.photoMediaIds.includes(id) ? form.photoMediaIds.filter((x) => x !== id) : [...form.photoMediaIds, id]);

  const save = async () => {
    setErr(null);
    try {
      const a = album ? await update.mutateAsync({ id: album.id, input: form }) : await create.mutateAsync(form);
      toast(album ? "Album saved" : "Album created");
      onSaved?.(a);
      onClose();
    } catch (e) {
      setErr(e);
    }
  };

  return (
    <Modal open={open} onClose={onClose} title={album ? "Edit album" : "New album"} size="lg"
      footer={<><Button onClick={onClose} disabled={saving}>Cancel</Button><Button variant="primary" onClick={save} loading={saving}>{album ? "Save album" : "Create album"}</Button></>}>
      <form className="space-y-5" onSubmit={(e) => { e.preventDefault(); save(); }}>
        <TextInput label="Title" value={form.title} maxLength={200} required error={fields.title} onChange={(e) => set("title", e.target.value)} placeholder="Grandma's 80th birthday" />

        <fieldset>
          <legend className="mb-1 block text-sm font-medium text-stone-700 dark:text-stone-300">Size</legend>
          <div className="grid grid-cols-3 gap-2">
            {SIZES.map((s) => {
              const checked = form.size === s.key;
              return (
                <label key={s.key} className={`cursor-pointer rounded-lg px-3 py-2 text-center text-sm font-medium ring-1 focus-within:ring-2 focus-within:ring-brand-500 ${checked ? "bg-brand-50 ring-brand-500 dark:bg-brand-900/30" : "ring-stone-300 dark:ring-stone-700"} ${atWhcc && !checked ? "cursor-not-allowed opacity-50" : ""}`}>
                  <input type="radio" name="whcc-size" className="sr-only" value={s.key} checked={checked} disabled={atWhcc && !checked} onChange={() => set("size", s.key as SizeKey)} />
                  {s.label}
                </label>
              );
            })}
          </div>
          {fields.size && <p className="mt-1 text-xs text-red-600 dark:text-red-400">{fields.size}</p>}
          <p className="mt-1 text-xs text-stone-500">
            {atWhcc ? "The size is fixed now that WHCC has the album." : "Cover, paper and the other choices are made in WHCC's editor."}
          </p>
        </fieldset>

        {atWhcc ? (
          <Field label={`Photos (${album!.sentPhotoMediaIds.length} sent to WHCC)`}>
            <p className="rounded-lg bg-stone-50 px-3 py-2 text-sm text-stone-600 ring-1 ring-stone-200 dark:bg-stone-800/50 dark:text-stone-300 dark:ring-stone-700">
              These photos were sent to WHCC when the album was first opened in the editor. WHCC can't take more photos from Holocron for an
              album it already has. To add more, upload them inside WHCC's editor, or use <strong>Start over at WHCC</strong> on the album page.
            </p>
            {fields.photoMediaIds && <p className="text-xs text-red-600 dark:text-red-400">{fields.photoMediaIds}</p>}
          </Field>
        ) : (
          <Field label={`Photos (${form.photoMediaIds.length} chosen)`} hint="Chosen photos are sent to WHCC's editor the first time you open it, ready to place on the pages. Choose them all before then.">
            {photos.isPending ? <Spinner /> : photos.isError ? <InlineError error={photos.error} /> : photos.data.items.length === 0 ? (
              <p className="text-sm text-stone-500">No photos in the media library yet.</p>
            ) : (
              <div className="grid max-h-64 grid-cols-4 gap-2 overflow-y-auto p-1 sm:grid-cols-6">
                {photos.data.items.map((m) => {
                  const on = form.photoMediaIds.includes(m.id);
                  return (
                    <button type="button" key={m.id} aria-pressed={on} aria-label={m.title || m.originalName} onClick={() => togglePhoto(m.id)}
                      className={`relative aspect-square overflow-hidden rounded-md ring-2 ${on ? "ring-brand-500" : "ring-transparent hover:ring-stone-300 dark:hover:ring-stone-600"}`}>
                      <MediaThumb m={m} />
                      {on && <span className="absolute right-1 top-1 rounded-full bg-brand-600 px-1.5 text-xs text-white">✓</span>}
                    </button>
                  );
                })}
              </div>
            )}
            {fields.photoMediaIds && <p className="text-xs text-red-600 dark:text-red-400">{fields.photoMediaIds}</p>}
          </Field>
        )}

        <TextArea label="Notes" rows={3} maxLength={5000} value={form.notes} error={fields.notes} onChange={(e) => set("notes", e.target.value)} />
        {err && !Object.keys(fields).length ? <InlineError error={err} /> : null}
      </form>
    </Modal>
  );
}
