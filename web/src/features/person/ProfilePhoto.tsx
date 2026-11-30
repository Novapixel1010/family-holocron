import { useState } from "react";
import { useSetPortrait } from "@/api/hooks";
import type { Person } from "@/api/types";
import { Avatar } from "@/components/ui/Avatar";
import { MenuButton, type MenuItem } from "@/components/ui/Menu";
import { ConfirmDialog } from "@/components/ui/Modal";
import { InlineError } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { MediaPickerModal } from "@/features/media/MediaPickerModal";
import { personName } from "@/lib/format";

/** The profile photo; editors can click it to pick an uploaded image or remove the photo. */
export function ProfilePhoto({ person, canEdit, size = 96 }: { person: Person; canEdit: boolean; size?: number }) {
  const name = personName(person);
  const [picking, setPicking] = useState(false);
  const [removing, setRemoving] = useState(false);
  const setPortrait = useSetPortrait();
  const toast = useToast();
  if (!canEdit) return <Avatar name={name} sex={person.sex} mediaId={person.portraitMediaId} size={size} />;

  const items: MenuItem[] = [{ label: "Select from Uploaded Media", onSelect: () => setPicking(true) }];
  if (person.portraitMediaId) items.push({ label: "Remove Photo", onSelect: () => { setPortrait.reset(); setRemoving(true); }, danger: true });

  return (
    <>
      <MenuButton label={`Profile photo of ${name}: change or remove`} items={items}
        className="group relative block rounded-full focus:outline-none focus-visible:ring-2 focus-visible:ring-brand-500 focus-visible:ring-offset-2 dark:focus-visible:ring-offset-stone-950">
        <Avatar name={name} sex={person.sex} mediaId={person.portraitMediaId} size={size} />
        <span aria-hidden="true" className="absolute inset-0 flex items-center justify-center rounded-full bg-stone-900/0 text-xs font-medium text-white opacity-0 transition group-hover:bg-stone-900/55 group-hover:opacity-100 group-focus-visible:bg-stone-900/55 group-focus-visible:opacity-100">
          {person.portraitMediaId ? "Change photo" : "Add photo"}
        </span>
        <span aria-hidden="true" className="absolute bottom-0.5 right-0.5 flex h-7 w-7 items-center justify-center rounded-full bg-white text-sm shadow ring-1 ring-stone-200 dark:bg-stone-800 dark:ring-stone-600">✎</span>
      </MenuButton>
      {picking && <MediaPickerModal person={person} onClose={() => setPicking(false)} />}
      <ConfirmDialog open={removing} title="Remove profile photo?" confirmLabel="Remove Photo" loading={setPortrait.isPending}
        onClose={() => setRemoving(false)} error={<InlineError error={setPortrait.error} />}
        onConfirm={async () => {
          try {
            await setPortrait.mutateAsync({ personId: person.id, mediaId: null });
            toast(`Profile photo removed for ${name}`);
            setRemoving(false);
          } catch { /* shown inline */ }
        }}>
        <p>{name} will show their initials instead. The image stays in Media.</p>
      </ConfirmDialog>
    </>
  );
}
