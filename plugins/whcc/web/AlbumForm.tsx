import { useEffect, useMemo, useState } from "react";
import { ApiError } from "@/api/client";
import { useMediaList } from "@/api/hooks";
import { Button } from "@/components/ui/Button";
import { Field, inputClass, TextArea, TextInput } from "@/components/ui/Field";
import { Modal } from "@/components/ui/Modal";
import { InlineError, Spinner } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { MediaThumb } from "@/features/media/MediaGrid";
import { useAlbumMutations, useCatalog, type Album, type AlbumInput, type SizeKey } from "./api";
import { coverTemplateSuggestions, money, SIZES } from "./model";

const blank: AlbumInput = { title: "", size: "10x10", coverTemplate: "10x10 - Cover A.psd", options: {}, photoMediaIds: [], notes: "" };

export function AlbumForm({ open, onClose, album, keyConfigured, onSaved }: {
  open: boolean; onClose: () => void; album?: Album; keyConfigured: boolean; onSaved?: (a: Album) => void;
}) {
  const toast = useToast();
  const { create, update } = useAlbumMutations();
  const catalog = useCatalog(open && keyConfigured);
  const photos = useMediaList({ type: "image", limit: 200 }, open);
  const [form, setForm] = useState<AlbumInput>(blank);
  const [err, setErr] = useState<unknown>(null);
  const sizeLocked = !!album?.configuredProductId;

  useEffect(() => {
    if (!open) return;
    setErr(null);
    setForm(album ? { title: album.title, size: album.size, coverTemplate: album.coverTemplate, options: { ...album.options }, photoMediaIds: [...album.photoMediaIds], notes: album.notes } : blank);
  }, [open, album]);

  const fields = err instanceof ApiError ? err.fields : {};
  const saving = create.isPending || update.isPending;
  const priceBySize = useMemo(() => new Map(catalog.data?.sizes.map((s) => [s.key, s]) ?? []), [catalog.data]);
  const set = <K extends keyof AlbumInput>(k: K, v: AlbumInput[K]) => setForm((f) => ({ ...f, [k]: v }));

  const pickSize = (k: SizeKey) => {
    setForm((f) => {
      // Keep a custom template name; swap a suggested one to the new size.
      const suggested = SIZES.some((s) => f.coverTemplate.startsWith(`${s.label} - Cover `));
      return { ...f, size: k, coverTemplate: suggested ? f.coverTemplate.replace(/^.+? - Cover /, `${SIZES.find((s) => s.key === k)!.label} - Cover `) : f.coverTemplate };
    });
  };

  const togglePhoto = (id: number) => set("photoMediaIds", form.photoMediaIds.includes(id) ? form.photoMediaIds.filter((x) => x !== id) : [...form.photoMediaIds, id]);

  const save = async () => {
    setErr(null);
    const options = Object.fromEntries(Object.entries(form.options).filter(([, v]) => v));
    try {
      const a = album ? await update.mutateAsync({ id: album.id, input: { ...form, options } }) : await create.mutateAsync({ ...form, options });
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
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
            {SIZES.map((s) => {
              const info = priceBySize.get(s.key);
              const checked = form.size === s.key;
              return (
                <label key={s.key} className={`cursor-pointer rounded-lg px-3 py-2 text-sm ring-1 focus-within:ring-2 focus-within:ring-brand-500 ${checked ? "bg-brand-50 ring-brand-500 dark:bg-brand-900/30" : "ring-stone-300 dark:ring-stone-700"} ${sizeLocked && !checked ? "cursor-not-allowed opacity-50" : ""}`}>
                  <input type="radio" name="whcc-size" className="sr-only" value={s.key} checked={checked} disabled={sizeLocked && !checked} onChange={() => pickSize(s.key)} />
                  <span className="block font-medium">{s.label}</span>
                  <span className="block text-xs text-stone-500">
                    {!keyConfigured ? "Price needs WHCC" : catalog.isPending ? "Loading price…" : info?.available === false ? "Not offered" : info?.price ? `from ${money(info.price)}` : "—"}
                  </span>
                </label>
              );
            })}
          </div>
          {fields.size && <p className="mt-1 text-xs text-red-600 dark:text-red-400">{fields.size}</p>}
          <p className="mt-1 text-xs text-stone-500">
            {sizeLocked ? "The size is fixed once the album exists at WHCC." : "Catalog price per album, before shipping, tax and extras."}
          </p>
        </fieldset>

        <Field label="Cover template" htmlFor="whcc-cover" error={fields.coverTemplate} hint="The WHCC cover .psd this album is designed with.">
          <input id="whcc-cover" list="whcc-cover-list" className={inputClass} value={form.coverTemplate} maxLength={200} onChange={(e) => set("coverTemplate", e.target.value)} />
          <datalist id="whcc-cover-list">{coverTemplateSuggestions(form.size).map((t) => <option key={t} value={t} />)}</datalist>
        </Field>

        {keyConfigured && (
          <details className="rounded-lg ring-1 ring-stone-200 dark:ring-stone-800">
            <summary className="cursor-pointer px-3 py-2 text-sm font-medium">Cover and paper options</summary>
            <div className="grid gap-3 px-3 pb-3 sm:grid-cols-2">
              {catalog.isPending ? <Spinner /> : catalog.isError ? <InlineError error={catalog.error} /> : catalog.data.options.map((o) => (
                <Field key={o.field} label={o.name} htmlFor={`whcc-opt-${o.field}`}>
                  <select id={`whcc-opt-${o.field}`} className={inputClass} value={form.options[o.field] ?? ""} onChange={(e) => set("options", { ...form.options, [o.field]: e.target.value })}>
                    <option value="">WHCC default</option>
                    {o.values.filter((v) => v.enabled !== false).map((v) => <option key={v.id} value={v.id}>{v.name}</option>)}
                  </select>
                </Field>
              ))}
              {fields.options && <p className="text-xs text-red-600 dark:text-red-400 sm:col-span-2">{fields.options}</p>}
            </div>
          </details>
        )}

        <Field label={`Photos (${form.photoMediaIds.length} chosen)`} hint="Chosen photos are offered in WHCC's editor, where the pages are laid out.">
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

        <TextArea label="Notes" rows={3} maxLength={5000} value={form.notes} error={fields.notes} onChange={(e) => set("notes", e.target.value)} />
        {err && !Object.keys(fields).length ? <InlineError error={err} /> : null}
      </form>
    </Modal>
  );
}
