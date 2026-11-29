import { useEffect, useState, type FormEvent } from "react";
import { ApiError } from "@/api/client";
import { useCreatePerson, useCreateRelationship, useFamily } from "@/api/hooks";
import type { Person, RelationshipInput } from "@/api/types";
import { DateField } from "@/components/ui/DateField";
import { Select, TextInput } from "@/components/ui/Field";
import { Modal } from "@/components/ui/Modal";
import { PersonPicker } from "@/components/ui/PersonPicker";
import { Segmented } from "@/components/ui/Segmented";
import { InlineError } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { Button } from "@/components/ui/Button";
import { checkDate, checkVitals } from "@/lib/dates";
import { personName, SEX_OPTIONS, STATUS_OPTIONS, titleCase, type VitalStatus } from "@/lib/format";

export type RelativeKind = "parent" | "spouse" | "child";

export const PARENT_SUBTYPES = ["biological", "adopted", "step", "foster", "guardian", "unknown"];
export const SPOUSE_SUBTYPES = ["married", "partner", "engaged", "divorced", "separated", "widowed", "unknown"];

/** The person relatives are added to: a full Person, or a tree card's summary. */
export type Anchor = Pick<Person, "id" | "givenName" | "surname"> & { middleName?: string };

const NO_OTHER_PARENT = "";

/**
 * Links a parent, partner or child to `person`: someone already in the tree, or a new
 * person created here. A child can also be linked to one of `person`'s partners as
 * the other parent.
 */
export function AddRelativeModal({ person, kind, onClose, initialMode = "existing", onLinked }: {
  person: Anchor; kind: RelativeKind; onClose: () => void; initialMode?: "existing" | "new";
  onLinked?: (relative: Person) => void;
}) {
  const [mode, setMode] = useState<"existing" | "new">(initialMode);
  const [other, setOther] = useState<Person | null>(null);
  const [np, setNp] = useState({
    givenName: "", middleName: "", surname: kind === "child" || kind === "parent" ? person.surname : "",
    sex: "U" as Person["sex"], status: "living" as VitalStatus, birthDate: "", deathDate: "",
  });
  const [subtype, setSubtype] = useState(kind === "spouse" ? "married" : "biological");
  const [startDate, setStartDate] = useState("");
  const [birthTouched, setBirthTouched] = useState(false);
  const [deathTouched, setDeathTouched] = useState(false);
  const [sinceTouched, setSinceTouched] = useState(false);
  const since = checkDate(startDate);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const createPerson = useCreatePerson();
  const createRel = useCreateRelationship();
  const toast = useToast();
  const label = kind === "parent" ? "parent" : kind === "spouse" ? "partner" : "child";
  const fields = error instanceof ApiError ? error.fields : {};
  const vitals = checkVitals(np.birthDate, np.status === "deceased" ? np.deathDate : "");
  const anchorName = personName(person);

  // A child may also belong to one of this person's partners.
  const family = useFamily(person.id);
  const partners = kind === "child" ? (family.data?.spouses ?? []).map((s) => s.person) : [];
  const [otherParent, setOtherParent] = useState<string | null>(null); // null until the user or the default picks
  useEffect(() => {
    if (kind === "child" && otherParent === null && family.data) {
      // Preselect the only partner; with several, the user chooses.
      setOtherParent(family.data.spouses.length === 1 ? String(family.data.spouses[0].person.id) : NO_OTHER_PARENT);
    }
  }, [kind, otherParent, family.data]);
  const otherParentPerson = partners.find((p) => String(p.id) === otherParent) ?? null;

  // A link that already exists (409) is fine: retries after a partial failure must not fail.
  const link = async (input: RelationshipInput) => {
    try {
      await createRel.mutateAsync(input);
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 409 && err.code === "conflict" && /already/i.test(err.message))) throw err;
    }
  };

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setError(null);
    if ((mode === "new" && (vitals.birthError || vitals.deathError)) || (kind === "spouse" && since.error)) {
      setBirthTouched(true);
      setDeathTouched(true);
      setSinceTouched(true);
      return;
    }
    setBusy(true);
    try {
      let target = other;
      if (mode === "new") {
        const deceased = np.status === "deceased";
        target = await createPerson.mutateAsync({
          givenName: np.givenName, middleName: np.middleName, surname: np.surname, nickname: "", sex: np.sex,
          birthDate: vitals.birth ?? "", birthPlace: "", deathDate: deceased ? vitals.death ?? "" : "", deathPlace: "",
          deceased, about: "", portraitMediaId: null,
        });
        // If linking fails below, a retry must not create the person twice.
        setOther(target);
        setMode("existing");
      }
      if (!target) {
        setError(new ApiError(422, "validation", `Choose the ${label} to link.`));
        setBusy(false);
        return;
      }
      if (kind === "parent") {
        await link({ type: "parent", person1Id: target.id, person2Id: person.id, subtype, startDate: "", endDate: "", notes: "" });
      } else if (kind === "child") {
        await link({ type: "parent", person1Id: person.id, person2Id: target.id, subtype, startDate: "", endDate: "", notes: "" });
        if (otherParentPerson && otherParentPerson.id !== target.id) {
          await link({ type: "parent", person1Id: otherParentPerson.id, person2Id: target.id, subtype, startDate: "", endDate: "", notes: "" });
        }
      } else {
        await link({ type: "spouse", person1Id: person.id, person2Id: target.id, subtype, startDate: since.value, endDate: "", notes: "" });
      }
      const parents = otherParentPerson && kind === "child" ? ` of ${anchorName} and ${personName(otherParentPerson)}` : ` of ${anchorName}`;
      toast(`${personName(target)} linked as ${label}${parents}`);
      onLinked?.(target);
      onClose();
    } catch (err) {
      setError(err);
      setBusy(false);
    }
  };

  return (
    <Modal open onClose={onClose} title={`Add ${label} of ${anchorName}`}>
      <form onSubmit={submit} className="space-y-4" noValidate>
        <div className="flex gap-1 rounded-lg bg-stone-100 p-1 text-sm dark:bg-stone-800" role="radiogroup" aria-label={`Who is the ${label}?`}>
          {(["existing", "new"] as const).map((m) => (
            <button key={m} type="button" role="radio" aria-checked={mode === m} onClick={() => setMode(m)}
              className={`flex-1 rounded-md px-3 py-1.5 font-medium ${mode === m ? "bg-white shadow-sm dark:bg-stone-900" : "text-stone-500"}`}>
              {m === "existing" ? "Someone already in the tree" : "A new person"}
            </button>
          ))}
        </div>
        {mode === "existing" ? (
          <PersonPicker label={titleCase(label)} value={other} onChange={setOther} exclude={[person.id]} autoFocus />
        ) : (
          <div className="grid gap-3 sm:grid-cols-2">
            <TextInput label="Given names" value={np.givenName} onChange={(e) => setNp({ ...np, givenName: e.target.value })} error={fields.givenName} autoFocus />
            <TextInput label="Middle name (optional)" value={np.middleName} onChange={(e) => setNp({ ...np, middleName: e.target.value })} error={fields.middleName} />
            <TextInput label="Surname" value={np.surname} onChange={(e) => setNp({ ...np, surname: e.target.value })} error={fields.surname} />
            <Select label="Sex" value={np.sex} onChange={(e) => setNp({ ...np, sex: e.target.value as Person["sex"] })} error={fields.sex} options={SEX_OPTIONS} />
            <div className="sm:col-span-2">
              <Segmented label="Status" value={np.status} onChange={(v) => setNp({ ...np, status: v })} options={STATUS_OPTIONS} />
            </div>
            <DateField label="Birth date" value={np.birthDate} onChange={(v) => setNp({ ...np, birthDate: v })} onBlur={() => setBirthTouched(true)}
              error={(birthTouched && vitals.birthError) || fields.birthDate} />
            {np.status === "deceased" && (
              <DateField label="Death date (optional)" value={np.deathDate} onChange={(v) => setNp({ ...np, deathDate: v })} onBlur={() => setDeathTouched(true)}
                error={(deathTouched && vitals.deathError) || fields.deathDate} />
            )}
          </div>
        )}
        <Select label="Relationship" value={subtype} onChange={(e) => setSubtype(e.target.value)}
          options={(kind === "spouse" ? SPOUSE_SUBTYPES : PARENT_SUBTYPES).map((s) => ({ value: s, label: titleCase(s) }))} />
        {kind === "child" && partners.length > 0 && (
          <Select label="Other parent" value={otherParent ?? NO_OTHER_PARENT} onChange={(e) => setOtherParent(e.target.value)}
            hint={`Also link the child to one of ${anchorName}’s partners.`}
            options={[...partners.map((p) => ({ value: String(p.id), label: personName(p) })), { value: NO_OTHER_PARENT, label: "No other parent / not recorded" }]} />
        )}
        {kind === "spouse" && (
          <DateField label="Since (optional)" value={startDate} onChange={setStartDate} onBlur={() => setSinceTouched(true)}
            error={(sinceTouched && since.error) || fields.startDate} />
        )}
        <InlineError error={error} />
        <div className="flex justify-end gap-2">
          <Button onClick={onClose} disabled={busy}>Cancel</Button>
          <Button type="submit" variant="primary" loading={busy}>Link {label}</Button>
        </div>
      </form>
    </Modal>
  );
}
