import { useState } from "react";
import { Link } from "react-router-dom";
import { ApiError } from "@/api/client";
import { useDeleteRelationship, useFamily, useUpdateRelationship } from "@/api/hooks";
import type { Relationship, RelationshipInput, Relative } from "@/api/types";
import { Attribution } from "@/components/ui/Attribution";
import { DateField } from "@/components/ui/DateField";
import { Avatar } from "@/components/ui/Avatar";
import { Button } from "@/components/ui/Button";
import { Select, TextArea } from "@/components/ui/Field";
import { ConfirmDialog, Modal } from "@/components/ui/Modal";
import { EmptyState, InlineError, QueryBoundary } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { checkDateRange, formatDate, legacyDateHint } from "@/lib/dates";
import { lifespan, personName, titleCase } from "@/lib/format";
import type { PersonTabProps } from "@/plugins/registry";
import { AddRelativeModal, PARENT_SUBTYPES, SPOUSE_SUBTYPES, type RelativeKind } from "../AddRelativeModal";

type Kind = RelativeKind;

export function FamilyTab({ person, canEdit }: PersonTabProps) {
  const fam = useFamily(person.id);
  const [adding, setAdding] = useState<Kind | null>(null);
  const [editing, setEditing] = useState<Relationship | null>(null);
  return (
    <div>
      <QueryBoundary query={fam} errorTitle="Couldn't load family">
        {(f) => {
          const total = f.parents.length + f.spouses.length + f.children.length + f.siblings.length;
          return (
            <div className="space-y-6">
              {total === 0 && (
                <EmptyState icon="⚭" title="No relatives linked yet">
                  {canEdit ? "Link parents, partners and children to build the tree." : "No family members have been linked to this person."}
                </EmptyState>
              )}
              <Group title="Parents" items={f.parents} onAdd={canEdit ? () => setAdding("parent") : undefined} addLabel="Add parent" onEdit={canEdit ? setEditing : undefined} empty="No parents recorded." />
              <Group title="Partners & spouses" items={f.spouses} onAdd={canEdit ? () => setAdding("spouse") : undefined} addLabel="Add partner" onEdit={canEdit ? setEditing : undefined} empty="No partners recorded." />
              <Group title="Children" items={f.children} onAdd={canEdit ? () => setAdding("child") : undefined} addLabel="Add child" onEdit={canEdit ? setEditing : undefined} empty="No children recorded." />
              {f.siblings.length > 0 && <Group title="Siblings" items={f.siblings} empty="" note="Siblings share at least one parent." />}
            </div>
          );
        }}
      </QueryBoundary>
      {adding && <AddRelativeModal person={person} kind={adding} onClose={() => setAdding(null)} />}
      {editing && <EditRelationshipModal rel={editing} onClose={() => setEditing(null)} />}
    </div>
  );
}

function Group({ title, items, onAdd, addLabel, onEdit, empty, note }: {
  title: string; items: Relative[]; onAdd?: () => void; addLabel?: string; onEdit?: (r: Relationship) => void; empty: string; note?: string;
}) {
  if (!onAdd && items.length === 0) return null;
  return (
    <section>
      <div className="mb-2 flex items-center justify-between">
        <h3 className="font-semibold">{title}</h3>
        {onAdd && <Button size="sm" onClick={onAdd}>+ {addLabel}</Button>}
      </div>
      {note && <p className="mb-2 text-xs text-stone-500">{note}</p>}
      {items.length === 0 ? (
        <p className="text-sm text-stone-500">{empty}</p>
      ) : (
        <ul className="grid gap-2 sm:grid-cols-2">
          {items.map(({ person: p, relationship: r }) => (
            <li key={`${p.id}-${r?.id ?? "s"}`} className="flex items-center gap-3 rounded-xl bg-white p-3 shadow-sm ring-1 ring-stone-200 dark:bg-stone-900 dark:ring-stone-800">
              <Avatar name={personName(p)} sex={p.sex} mediaId={p.portraitMediaId} />
              <div className="min-w-0 flex-1">
                <Link to={`/people/${p.id}`} className="block truncate font-medium hover:underline">{personName(p)}</Link>
                <div className="text-xs text-stone-500">
                  {[lifespan(p), r && r.subtype !== "biological" && r.subtype !== "unknown" ? titleCase(r.subtype) : "", r?.startDate && `from ${formatDate(r.startDate)}`].filter(Boolean).join(" · ")}
                </div>
              </div>
              {onEdit && r && <Button size="sm" variant="ghost" onClick={() => onEdit(r)} aria-label={`Edit relationship with ${personName(p)}`}>Edit</Button>}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

function EditRelationshipModal({ rel, onClose }: { rel: Relationship; onClose: () => void }) {
  const [r, setR] = useState<RelationshipInput>({ type: rel.type, person1Id: rel.person1Id, person2Id: rel.person2Id, subtype: rel.subtype, startDate: rel.startDate, endDate: rel.endDate, notes: rel.notes });
  const [confirm, setConfirm] = useState(false);
  const update = useUpdateRelationship();
  const del = useDeleteRelationship();
  const toast = useToast();
  const fields = update.error instanceof ApiError ? update.error.fields : {};
  const range = checkDateRange(r.startDate, r.endDate, rel.startDate, rel.endDate);
  const [touched, setTouched] = useState({ start: false, end: false });
  return (
    <Modal open onClose={onClose} title={rel.type === "spouse" ? "Edit partnership" : "Edit parent link"}>
      <form className="space-y-4" onSubmit={async (e) => {
        e.preventDefault();
        setTouched({ start: true, end: true });
        if (range.start.error || range.end.error) return;
        try {
          await update.mutateAsync({ id: rel.id, input: { ...r, startDate: range.start.value, endDate: range.end.value } });
          toast("Relationship updated");
          onClose();
        } catch { /* inline */ }
      }}>
        <Select label="Type" value={r.subtype} onChange={(e) => setR({ ...r, subtype: e.target.value })} error={fields.subtype}
          options={(rel.type === "spouse" ? SPOUSE_SUBTYPES : PARENT_SUBTYPES).map((s) => ({ value: s, label: titleCase(s) }))} />
        {rel.type === "spouse" && (
          <div className="grid gap-3 sm:grid-cols-2">
            <DateField label="Start date" value={r.startDate} onChange={(v) => setR({ ...r, startDate: v })} onBlur={() => setTouched((t) => ({ ...t, start: true }))}
              error={(touched.start && range.start.error) || fields.startDate} hint={legacyDateHint(r.startDate, rel.startDate)} />
            <DateField label="End date" value={r.endDate} onChange={(v) => setR({ ...r, endDate: v })} onBlur={() => setTouched((t) => ({ ...t, end: true }))}
              error={(touched.end && range.end.error) || fields.endDate} hint={legacyDateHint(r.endDate, rel.endDate)} />
          </div>
        )}
        <TextArea label="Notes" rows={3} value={r.notes} onChange={(e) => setR({ ...r, notes: e.target.value })} />
        <Attribution value={rel} />
        <InlineError error={update.error} />
        <div className="flex flex-wrap justify-between gap-2">
          <Button variant="danger" onClick={() => setConfirm(true)}>Remove link</Button>
          <div className="flex gap-2">
            <Button onClick={onClose}>Cancel</Button>
            <Button type="submit" variant="primary" loading={update.isPending}>Save</Button>
          </div>
        </div>
      </form>
      <ConfirmDialog open={confirm} title="Remove this relationship?" confirmLabel="Remove" onClose={() => setConfirm(false)} loading={del.isPending}
        error={<InlineError error={del.error} />}
        onConfirm={async () => {
          try {
            await del.mutateAsync(rel.id);
            toast("Relationship removed");
            onClose();
          } catch { /* inline */ }
        }}>
        Both people stay in the tree; only the link between them is removed.
      </ConfirmDialog>
    </Modal>
  );
}
