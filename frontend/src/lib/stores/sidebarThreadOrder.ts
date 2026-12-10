import { createStore } from '../utils/store.svelte';

/**
 * Sidebar navigation order is owned by the rendered sidebar tree: it already
 * accounts for project grouping, collapsed active-thread pins, filters, and
 * truncation. Keep the DOM query isolated here so pane-focused navigation code
 * does not duplicate the sidebar's sorting rules. A collapsed sidebar renders
 * no rows: components/sidebar/sidebarListing.ts lists its jump targets.
 */
export function getVisibleSidebarThreadIds(
  root: ParentNode | null = typeof document === 'undefined' ? null : document,
): string[] {
  if (!root) return [];
  return Array.from(root.querySelectorAll<HTMLElement>('[data-sidebar-thread-id]'))
    .map((el) => el.dataset.sidebarThreadId)
    .filter((id): id is string => !!id);
}

export const SIDEBAR_JUMP_LIMIT = 9;

const store = createStore();
// A clicked group header, and the thread open at that click.
const pickedGroup = store.value<{ groupId: string; threadId: string | null } | null>(() => null);

/** A group header click: its group leads group-aware jumps until another thread opens. */
export function pickJumpGroup(groupId: string, openThreadId: string | null): void {
  pickedGroup.current = { groupId, threadId: openThreadId };
}

/** The focused pane's thread changed; opening any other thread drops the pick. */
export function noteFocusedThread(threadId: string | null): void {
  if (pickedGroup.current && pickedGroup.current.threadId !== threadId) pickedGroup.current = null;
}

/** The picked group while its header is rendered (a deleted group drops out). */
export function getPickedJumpGroup(
  root: ParentNode | null = typeof document === 'undefined' ? null : document,
): string | null {
  const id = pickedGroup.current?.groupId ?? null;
  if (id === null || !root) return null;
  const headers = root.querySelectorAll<HTMLElement>('[data-sidebar-group-id]');
  return Array.from(headers).some((el) => el.dataset.sidebarGroupId === id) ? id : null;
}

/**
 * Numbered jumps count only front-burner pin targets, across projects.
 * `groupAware`: they count the rendered rows of the picked group (a clicked
 * header), else of the active thread's group, when there is one.
 */
export function getSidebarJumpThreadIds(
  root: ParentNode | null = typeof document === 'undefined' ? null : document,
  groupAware = false,
): string[] {
  if (!root) return [];
  const groupId = groupAware ? getPickedJumpGroup(root) ?? activeGroupId(root) : null;
  const rows = groupId === null
    ? root.querySelectorAll<HTMLElement>('[data-sidebar-thread-id][data-sidebar-jump-target]')
    : groupRows(root, groupId);
  const ids = new Set<string>();
  for (const row of rows) {
    const id = row.dataset.sidebarThreadId;
    if (!id) continue;
    ids.add(id);
    if (ids.size === SIDEBAR_JUMP_LIMIT) break;
  }
  return [...ids];
}

/** The group of the focused pane's thread row, or null when it is not in one. */
function activeGroupId(root: ParentNode): string | null {
  const active = root.querySelector('[data-group-member] [data-focused] [data-sidebar-thread-id]');
  return active?.closest<HTMLElement>('[data-group-member]')?.dataset.groupMember || null;
}

function groupRows(root: ParentNode, groupId: string): HTMLElement[] {
  return Array.from(root.querySelectorAll<HTMLElement>('[data-group-member]'))
    .filter((member) => member.dataset.groupMember === groupId)
    .flatMap((member) => Array.from(member.querySelectorAll<HTMLElement>('[data-sidebar-thread-id]')));
}
