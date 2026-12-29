/**
 * Types of `GET /api/me/activity` (End-User API). The operation can add members, event
 * identifiers, and reference types, so `attributes` is not trusted to have a known shape.
 */

export interface EventReference {
  type: string;
  id: string;
  display_name: string;
}

export interface ActivityEntry {
  id: string;
  event: string;
  occurred_at: string;
  attributes: { references?: unknown } & Record<string, unknown>;
}

export interface ActivityPage {
  data: ActivityEntry[];
  /** Opaque. Present only when older entries exist. */
  next_cursor?: string;
}
