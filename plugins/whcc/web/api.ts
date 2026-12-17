import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "@/api/client";
import type { UserRef } from "@/api/types";

export const BASE = "/api/v1/plugins/whcc";

export type SizeKey = "10x10" | "11x14_h" | "11x14_v" | "12x12" | "9x12_h" | "9x12_v";

export interface AlbumSize {
  key: SizeKey;
  label: string;
  width: number;
  height: number;
}

export interface Permission {
  canPlaceOrder: boolean;
  canEdit: boolean;
  reason?: string;
}

/** Configuration status: names and presence only, never secret values. */
export interface WhccStatus {
  keyConfigured: boolean;
  keyEnv: string;
  stopped?: string;
  testHost: string;
  publicBaseUrl: string;
  publicUrlEnv: string;
  publicUrlFromEnv: boolean;
  /** Name of the WHCC account orders are placed on, e.g. "Mom's account". */
  accountName: string;
  webhookSecretSet: boolean;
  webhookSecretEnv: string;
  webhookCallbackUrl?: string;
  notesFile: string;
  sizes: AlbumSize[];
  permission: Permission;
}

/** A WHCC price: {value, code} or {value, currency}. */
export interface Price {
  value: string | number;
  code?: string;
  currency?: string;
}

export type EditorState = "not_started" | "in_editor" | "finished";

export interface Album {
  id: number;
  title: string;
  size: SizeKey;
  sizeLabel: string;
  coverTemplate: string;
  options: Record<string, string>;
  photoMediaIds: number[];
  notes: string;
  configuredProductId: string;
  /** Photos sent with the album's create at WHCC; WHCC's API can't add more later. */
  sentPhotoMediaIds: number[];
  editorState: EditorState;
  editorFinishedAt: string | null;
  /** Set while archived: hidden from the main list and read-only. */
  archivedAt: string | null;
  createdAt: string;
  updatedAt: string;
}

export interface AlbumInput {
  title: string;
  size: SizeKey;
  coverTemplate: string;
  options: Record<string, string>;
  photoMediaIds: number[];
  notes: string;
}

export interface Address {
  name: string;
  addr1: string;
  addr2?: string;
  city: string;
  state: string;
  zip: string;
  country: string;
  phone?: string;
}

export type OrderState = "draft" | "prepared" | "submitted" | "failed";

export interface ShippingOption {
  id: string;
  priority: string;
  label: string;
  price?: Price;
}

/** WhccOrderPrep: a staged album order. */
export interface OrderPrep {
  id: number;
  albumId: number;
  state: OrderState;
  quantity: number;
  recipient: Address;
  shippingPriority: string;
  instructions: string;
  reference: string;
  catalogSnapshot: {
    productName?: string;
    sizeLabel?: string;
    whccSizeId?: string;
    coverTemplate?: string;
    catalogPrice?: Price;
    priceExcludes?: string[];
    itemStatus?: string;
    itemSummary?: string[];
  };
  pricingSnapshot: {
    totalPrice?: Price & { total?: Price; subtotals?: Record<string, (Price & { label?: string }) | null> };
    shippingOptions?: ShippingOption[];
    shippingPriority?: string;
    isValidForSubmit?: boolean;
    calculatedAt?: string;
  };
  validation: { isValidForSubmit: boolean; issues: string[] };
  assets: { configuredProductId?: string; photoMediaIds?: number[]; editorState?: EditorState };
  idempotencyKey: string;
  submissionId: string;
  submissionStatus: string;
  orders: { confirmationId: string; status: string }[];
  lastEvent: string;
  error: string;
  preparedBy: UserRef | null;
  preparedAt: string | null;
  submittedBy: UserRef | null;
  submittedAt: string | null;
  createdAt: string;
  updatedAt: string;
}

/** What WHCC currently reports about the album's item. */
export interface AlbumDetails {
  configuredProductId: string;
  status: string;
  productName?: string;
  validForOrder: boolean;
  /** Current price of one album, before shipping and tax, including editor changes. */
  unitPrice?: Price;
  /** Choices WHCC reported when the album was created there. */
  selections: { name: string; value: string }[];
  createdPrice?: Price;
  createdAt?: string;
  issues: { level: string; message: string }[];
  proofUrl?: string;
  checkedAt: string;
}

export interface WhccSettingsData {
  publicBaseUrl: string;
  publicUrlFromEnv: boolean;
  publicUrlEnv: string;
  accountName: string;
  accountNameIsDefault: boolean;
}

export interface OrderInput {
  quantity: number;
  recipient: Address;
  shippingPriority: string;
  instructions: string;
  reference: string;
}

export interface RestrictionRow {
  user: UserRef;
  role: "admin" | "editor" | "viewer";
  status: string;
  canEdit: boolean;
  canPlaceOrder: boolean;
  restricted: boolean;
}

export interface SubscriptionInfo {
  callbackUri: string;
  secretSet: boolean;
  subscriptions: { id: string; callbackUri: string; eventTypes: string[]; version: number; status: string; description: string; forThisApp: boolean; reusable: boolean }[];
  notes?: string[];
  created?: boolean;
}

export const useWhccStatus = () => useQuery({ queryKey: ["whcc", "status"], queryFn: () => api.get<WhccStatus>(`${BASE}/status`) });

export const useAlbums = (archived = false) =>
  useQuery({ queryKey: ["whcc", "albums", archived], queryFn: () => api.get<Album[]>(`${BASE}/albums${archived ? "?archived=true" : ""}`) });

export const useAlbum = (id: number) => useQuery({ queryKey: ["whcc", "album", id], queryFn: () => api.get<Album>(`${BASE}/albums/${id}`) });

export const useAlbumDetails = (id: number, enabled: boolean) =>
  useQuery({ queryKey: ["whcc", "details", id], queryFn: () => api.get<AlbumDetails>(`${BASE}/albums/${id}/whcc-details`), enabled, staleTime: 2 * 60_000, retry: false });

export const useWhccSettings = () => useQuery({ queryKey: ["whcc", "settings"], queryFn: () => api.get<WhccSettingsData>(`${BASE}/settings`) });

export function useSaveWhccSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (patch: { publicBaseUrl?: string; accountName?: string }) => api.put<WhccSettingsData>(`${BASE}/settings`, patch),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["whcc"] }),
  });
}

export const useOrders = (albumId: number) =>
  useQuery({ queryKey: ["whcc", "orders", albumId], queryFn: () => api.get<OrderPrep[]>(`${BASE}/albums/${albumId}/orders`) });

function useInvalidate() {
  const qc = useQueryClient();
  return () => {
    qc.invalidateQueries({ queryKey: ["whcc"] });
    qc.invalidateQueries({ queryKey: ["audit"] });
  };
}

export function useAlbumMutations() {
  const done = useInvalidate();
  return {
    create: useMutation({ mutationFn: (in_: AlbumInput) => api.post<Album>(`${BASE}/albums`, in_), onSuccess: done }),
    update: useMutation({ mutationFn: ({ id, input }: { id: number; input: AlbumInput }) => api.put<Album>(`${BASE}/albums/${id}`, input), onSuccess: done }),
    remove: useMutation({ mutationFn: (id: number) => api.del(`${BASE}/albums/${id}`), onSuccess: done }),
    archive: useMutation({ mutationFn: ({ id, archived }: { id: number; archived: boolean }) => api.post<Album>(`${BASE}/albums/${id}/${archived ? "archive" : "unarchive"}`, {}), onSuccess: done }),
    startOver: useMutation({ mutationFn: (id: number) => api.post<Album>(`${BASE}/albums/${id}/start-over`, { confirm: true }), onSuccess: done }),
    // The editor link is a credential: returned to the caller only, never cached.
    editorLink: useMutation({ mutationFn: (id: number) => api.post<{ url: string; configuredProductId: string }>(`${BASE}/albums/${id}/editor-link`, {}), onSuccess: done }),
  };
}

export function useOrderMutations() {
  const done = useInvalidate();
  return {
    create: useMutation({ mutationFn: ({ albumId, input }: { albumId: number; input: OrderInput }) => api.post<OrderPrep>(`${BASE}/albums/${albumId}/orders`, input), onSuccess: done }),
    update: useMutation({ mutationFn: ({ id, input }: { id: number; input: OrderInput }) => api.put<OrderPrep>(`${BASE}/orders/${id}`, input), onSuccess: done }),
    remove: useMutation({ mutationFn: (id: number) => api.del(`${BASE}/orders/${id}`), onSuccess: done }),
    prepare: useMutation({ mutationFn: (id: number) => api.post<OrderPrep>(`${BASE}/orders/${id}/prepare`, {}), onSuccess: done }),
    submit: useMutation({ mutationFn: (id: number) => api.post<OrderPrep>(`${BASE}/orders/${id}/submit`, { confirm: true }), onSettled: done }),
    refresh: useMutation({ mutationFn: (id: number) => api.post<OrderPrep>(`${BASE}/orders/${id}/refresh`, {}), onSuccess: done }),
  };
}

export const useRestrictions = () => useQuery({ queryKey: ["whcc", "restrictions"], queryFn: () => api.get<RestrictionRow[]>(`${BASE}/restrictions`) });

export function useSetRestriction() {
  const done = useInvalidate();
  return useMutation({
    mutationFn: ({ userId, canPlaceOrder }: { userId: number; canPlaceOrder: boolean }) => api.put<RestrictionRow>(`${BASE}/restrictions/${userId}`, { canPlaceOrder }),
    onSuccess: done,
  });
}

export const useSubscription = (enabled: boolean) =>
  useQuery({ queryKey: ["whcc", "subscription"], queryFn: () => api.get<SubscriptionInfo>(`${BASE}/subscription`), enabled, retry: false });

export function useSubscriptionMutations() {
  const qc = useQueryClient();
  return {
    ensure: useMutation({ mutationFn: () => api.post<SubscriptionInfo>(`${BASE}/subscription`, {}), onSuccess: (d) => qc.setQueryData(["whcc", "subscription"], d) }),
    test: useMutation({ mutationFn: () => api.post<{ queued: string; subscriptionId: string }>(`${BASE}/subscription/test`, { eventType: "order.accepted" }) }),
  };
}
