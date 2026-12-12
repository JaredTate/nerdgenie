/**
 * Comparing one snapshot with the one before it.
 *
 * Every action returns a diff: what changed, and whether what the model said it
 * expected actually happened. The comparison is what lets a small model see the
 * result of its own action without re-reading the whole page.
 *
 * The idea of marking the elements that were not in the previous snapshot, so
 * that the model can see what its action produced, is borrowed from browser-use's
 * page serializer at docs/reference/browser-use/serializer.py, which stars new
 * elements and marks nothing at all on the first snapshot. The code is fresh.
 */
import { judge, type AimedAt, type Change } from "./expectation.js";
import type { Diff, Snapshot, SnapshotElement, Wall } from "./types.js";

/**
 * Mark the elements whose ref was not in the previous snapshot. A ref stays with
 * an element for as long as it is on the page, so a ref that is new means an
 * element that is new. On the very first snapshot nothing is marked, because
 * everything would be, and a page of stars tells the model nothing.
 */
export function markNewElements(
  before: readonly SnapshotElement[] | null,
  current: readonly SnapshotElement[],
): SnapshotElement[] {
  if (before === null) {
    return current.map((element) => ({ ...element }));
  }
  const known = new Set(before.map((element) => element.ref));
  return current.map((element) =>
    known.has(element.ref) ? { ...element } : { ...element, new: true as const },
  );
}

/** The most new lines of text a diff carries; a page rewritten whole is a new page, not a change. */
const MOST_NEW_LINES = 12;

/**
 * The lines of the page's text that were not there before, in the page's order,
 * capped. There are none on the very first snapshot, because everything would be
 * new, and none when the text is as it was. The old lines are counted, not
 * merely kept as a set: a turn indicator that goes from X to O while the
 * scoreboard already says O is one more O than before, and a set would have
 * called that click "nothing changed", which is what run 29's model heard
 * twenty times over.
 */
function linesThatAppeared(before: Snapshot | null, after: Snapshot): string[] {
  if (before === null) {
    return [];
  }
  const was = new Map<string, number>();
  for (const line of before.text.split("\n")) {
    was.set(line, (was.get(line) ?? 0) + 1);
  }
  const appeared: string[] = [];
  for (const line of after.text.split("\n")) {
    const left = was.get(line) ?? 0;
    if (left > 0) {
      was.set(line, left - 1);
      continue;
    }
    if (line.trim() !== "" && !appeared.includes(line)) {
      appeared.push(line);
      if (appeared.length === MOST_NEW_LINES) {
        break;
      }
    }
  }
  return appeared;
}

/** What one action changed, worked out from the two snapshots around it. */
function changeBetween(
  before: Snapshot | null,
  after: Snapshot,
  newTab: string,
  aimedAt: AimedAt | null,
): Change {
  const stillHere = new Set(after.elements.map((element) => element.ref));
  const removedCount =
    before === null
      ? 0
      : before.elements.filter((element) => !stillHere.has(element.ref)).length;
  return {
    urlChanged: before !== null && before.url !== after.url,
    url: after.url,
    titleChanged: before !== null && before.title !== after.title,
    title: after.title,
    newElements: after.elements.filter((element) => element.new === true),
    newText: linesThatAppeared(before, after),
    removedCount,
    dialog: after.dialog,
    newTab,
    download: after.download,
    aimedAt,
  };
}

/** What a diff says when the page never stopped moving. */
const NEVER_CAME_TO_REST =
  "the page kept changing and never came to rest, so this is the page as it stood";

/** Everything the diff builder needs to know about one action. */
export interface DiffInput {
  /** The snapshot before the action, or null when there was none. */
  before: Snapshot | null;
  /** The snapshot after the page settled. */
  after: Snapshot;
  /** What the model said it expected to happen. */
  expectation: string;
  /** The id of a tab that appeared during the action, or the empty string. */
  newTab: string;
  /** The wall the action ran into, or null. */
  wall: Wall | null;
  /** Whether the page came to rest within the limit. */
  settled: boolean;
  /**
   * The element the action was aimed at. Left out for an action aimed at no
   * element at all, such as a key press or a scroll.
   */
  aimedAt?: AimedAt | null;
  /**
   * When true and expectation is empty, a step whose action changes canvas or
   * animation state without mutating the DOM outline still counts as met.
   */
  allowNoChange?: boolean;
}

/**
 * Build the diff for one action. A wall always wins: the expectation is not met,
 * and `seen` says which wall stopped the worker, because the model's next move is
 * to hand the browser to the user rather than to try again.
 */
export function buildDiff(input: DiffInput): Diff {
  const change = changeBetween(input.before, input.after, input.newTab, input.aimedAt ?? null);
  const verdict =
    input.wall !== null
      ? {
          expectationMet: false,
          seen: `the browser hit a ${input.wall.kind} wall: ${input.wall.detail}`,
          under: "",
        }
      : input.allowNoChange && input.expectation.trim() === ""
        ? { expectationMet: true, seen: "" }
        : judge(input.expectation, change);
  // A page that never came to rest is worth saying out loud whatever the verdict,
  // because it changes what the answer is worth: it is the page as it stood, not
  // the page as it ended up.
  const seen = input.settled
    ? verdict.seen
    : verdict.seen === ""
      ? NEVER_CAME_TO_REST
      : `${NEVER_CAME_TO_REST}; ${verdict.seen}`;
  return {
    urlChanged: change.urlChanged,
    url: change.url,
    newElements: change.newElements,
    newText: change.newText,
    dialog: change.dialog,
    newTab: change.newTab,
    download: change.download,
    expectationMet: verdict.expectationMet,
    seen,
    under: "",
    aimedState: "",
    wall: input.wall,
    settled: input.settled,
    snapshot: input.after,
  };
}
